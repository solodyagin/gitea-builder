package config

import (
	"fmt"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// ZitadelRole задаёт локальные права для одного ключа роли проекта Zitadel.
type ZitadelRole struct {
	Role                 string `yaml:"role"`
	CanCreateProjects    bool   `yaml:"can_create_projects"`
	CanStopSharedBuilds  bool   `yaml:"can_stop_shared_builds"`
	CanCancelSharedTasks bool   `yaml:"can_cancel_shared_tasks"`
}

// UnmarshalYAML отвергает неизвестные поля карты прав, чтобы опечатки не меняли доступ молча.
func (mapping *ZitadelRole) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("zitadel role mapping must be an object")
	}
	for index := 0; index < len(node.Content); index += 2 {
		switch node.Content[index].Value {
		case "role", "can_create_projects", "can_stop_shared_builds", "can_cancel_shared_tasks":
		default:
			return fmt.Errorf("unknown Zitadel role mapping field %q", node.Content[index].Value)
		}
	}
	type plain ZitadelRole
	return node.Decode((*plain)(mapping))
}

// validateRoles проверяет непустую карту и ключи, безопасные для включения в OAuth scope.
func (settings Zitadel) validateRoles() error {
	if len(settings.RoleMapping) == 0 {
		return fmt.Errorf("zitadel.role_mapping is required when Zitadel is enabled")
	}
	for key, permissions := range settings.RoleMapping {
		if key == "" || len(key) > 255 || strings.ContainsFunc(key, func(value rune) bool { return unicode.IsSpace(value) || unicode.IsControl(value) }) {
			return fmt.Errorf("invalid Zitadel role key")
		}
		if permissions.Role != "viewer" && permissions.Role != "operator" && permissions.Role != "admin" {
			return fmt.Errorf("invalid local role in zitadel.role_mapping")
		}
	}
	return nil
}

// Permissions объединяет только явно разрешённые роли с приоритетом admin > operator > viewer.
func (settings Zitadel) Permissions(keys []string) (ZitadelRole, bool) {
	permissions := ZitadelRole{}
	found := false
	ranks := map[string]int{"viewer": 1, "operator": 2, "admin": 3}
	for _, key := range keys {
		mapping, exists := settings.RoleMapping[key]
		if !exists {
			continue
		}
		found = true
		if ranks[mapping.Role] > ranks[permissions.Role] {
			permissions.Role = mapping.Role
		}
		permissions.CanCreateProjects = permissions.CanCreateProjects || mapping.CanCreateProjects
		permissions.CanStopSharedBuilds = permissions.CanStopSharedBuilds || mapping.CanStopSharedBuilds
		permissions.CanCancelSharedTasks = permissions.CanCancelSharedTasks || mapping.CanCancelSharedTasks
	}
	return permissions, found
}
