package config

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestZitadelConfiguration(t *testing.T) {
	for _, test := range []struct {
		issuer, client string
		valid          bool
	}{
		{"https://identity.example", "client", true},
		{"http://127.0.0.1:9000", "client", true},
		{"http://identity.example", "client", false},
		{"https://identity.example/", "client", false},
		{"https://identity.example?issuer=another", "client", false},
		{"https://user:password@identity.example", "client", false},
		{"https://identity.example", "", false},
	} {
		if err := (Zitadel{Enabled: true, Issuer: test.issuer, ClientID: test.client, RoleMapping: map[string]ZitadelRole{"viewer": {Role: "viewer"}}}).Validate(); (err == nil) != test.valid {
			t.Errorf("%s: %v", test.issuer, err)
		}
	}
}

func TestZitadelRoleMappingValidationAndUnion(t *testing.T) {
	for _, mapping := range []map[string]ZitadelRole{nil, {}, {"bad key": {Role: "viewer"}}, {"valid": {Role: "root"}}} {
		settings := Zitadel{Enabled: true, Issuer: "https://identity.example", ClientID: "client", RoleMapping: mapping}
		if err := settings.Validate(); err == nil {
			t.Fatal("invalid role mapping accepted", mapping)
		}
	}
	settings := Zitadel{RoleMapping: map[string]ZitadelRole{"reader": {Role: "viewer"}, "operator": {Role: "operator", CanCancelSharedTasks: true}, "developer": {Role: "viewer", CanCreateProjects: true}, "administrator": {Role: "admin"}}}
	permissions, allowed := settings.Permissions([]string{"unknown", "developer", "operator", "administrator"})
	if !allowed || permissions.Role != "admin" || !permissions.CanCreateProjects || !permissions.CanCancelSharedTasks || permissions.CanStopSharedBuilds {
		t.Fatal(permissions, allowed)
	}
	if _, allowed := settings.Permissions([]string{"unknown"}); allowed {
		t.Fatal("unknown role allowed")
	}
}

func TestZitadelUnknownRoleFieldsAreRejected(t *testing.T) {
	var settings Zitadel
	if err := yaml.Unmarshal([]byte("role_mapping:\n  reader:\n    role: viewer\n    can_create_project: true\n"), &settings); err == nil {
		t.Fatal("unknown mapping field accepted")
	}
}
