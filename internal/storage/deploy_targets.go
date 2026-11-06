package storage

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"gorm.io/gorm"
)

var ErrTargetForbidden = errors.New("server is not available for personal projects")

// ResolvedTarget holds credentials read once at build start, never returned by the API.
type ResolvedTarget struct {
	Target  DeployTarget
	Project Project
	Proxy   Project
}

// ResolveDeployTargets проверяет цели деплоя и фиксирует параметры SSH-серверов и HAProxy для сборки.
func ResolveDeployTargets(db *gorm.DB, project Project) ([]ResolvedTarget, error) {
	if len(project.DeployTargets) > 100 {
		return nil, errors.New("at most 100 deployment targets allowed")
	}
	result := make([]ResolvedTarget, 0, len(project.DeployTargets))
	token := regexp.MustCompile(`^[a-zA-Z0-9_.:-]+$`)
	service := regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.@-]*$`)
	resolve := func(id uint) (Project, error) {
		var server DeployServer
		if id == 0 || db.First(&server, id).Error != nil {
			return Project{}, errors.New("deployment server unavailable")
		}
		if project.OwnerID != nil && !server.AllowPersonalProjects {
			return Project{}, ErrTargetForbidden
		}
		if server.Kind != "" && server.Kind != "ssh" {
			return Project{}, errors.New("rolling targets require SSH servers")
		}
		return Project{DeployServerID: &server.ID, DeployHost: server.Host, DeployPort: server.Port, DeployUser: server.User, SSHKey: server.SSHKey, ServerHostKey: server.HostKey}, nil
	}
	seen := map[string]bool{}
	for index, target := range project.DeployTargets {
		if err := ValidateDeployCommands(target.PreStartCommand, target.RollbackCommand, target.CommandTimeoutSeconds, project.AutoRollback); err != nil {
			return nil, fmt.Errorf("target %d: %w", index+1, err)
		}
		if err := ValidateHealthCheck(target.HealthCheck); err != nil {
			return nil, err
		}
		if target.Artifact == "" || path.IsAbs(target.Artifact) || path.Clean(target.Artifact) != target.Artifact || target.Artifact == "." || strings.HasPrefix(target.Artifact, "../") || strings.ContainsAny(target.Artifact, "\\\x00\r\n") {
			return nil, fmt.Errorf("target %d: artifact must be a relative file path", index+1)
		}
		if !path.IsAbs(target.DeployPath) || path.Clean(target.DeployPath) != target.DeployPath || target.DeployPath == "/" || strings.ContainsAny(target.DeployPath, "\x00\r\n") || !service.MatchString(target.ServiceName) {
			return nil, fmt.Errorf("target %d: absolute file path and valid systemd service required", index+1)
		}
		key := fmt.Sprintf("%d:%s", target.ServerID, target.DeployPath)
		if seen[key] {
			return nil, errors.New("duplicate deployment destination")
		}
		seen[key] = true
		destination, err := resolve(target.ServerID)
		if err != nil {
			return nil, err
		}
		destination.DeployPath, destination.ServiceName, destination.Rootless = target.DeployPath, target.ServiceName, target.Rootless
		resolvedTarget := ResolvedTarget{Target: target, Project: destination}
		if proxyTarget := target.HAProxy; proxyTarget != nil {
			if !path.IsAbs(proxyTarget.Socket) || path.Clean(proxyTarget.Socket) != proxyTarget.Socket || proxyTarget.Socket == "/" || strings.ContainsAny(proxyTarget.Socket, "\x00\r\n,\\") || !token.MatchString(proxyTarget.Backend) || !token.MatchString(proxyTarget.Server) || proxyTarget.WaitSeconds < 0 || proxyTarget.WaitSeconds > 300 {
				return nil, errors.New("invalid HAProxy socket, backend, server or wait (0–300 seconds)")
			}
			resolvedTarget.Proxy, err = resolve(proxyTarget.ServerID)
			if err != nil {
				return nil, err
			}
		}
		result = append(result, resolvedTarget)
	}
	return result, nil
}

// DeployTargetReferences ищет ссылки на сервер в целях проекта, его окружений и HAProxy.
// При изменении каталога вызывается под блокировкой API.serversMu.
func DeployTargetReferences(db *gorm.DB, serverID uint, personalOnly bool) (bool, error) {
	var projects []Project
	query := db.Model(&Project{})
	if personalOnly {
		query = query.Where("owner_id IS NOT NULL")
	}
	if err := query.Find(&projects).Error; err != nil {
		return false, err
	}
	for _, project := range projects {
		targets := append([]DeployTarget(nil), project.DeployTargets...)
		if project.Environments != nil {
			targets = append(targets, project.Environments.Staging.DeployTargets...)
			targets = append(targets, project.Environments.Production.DeployTargets...)
		}
		for _, target := range targets {
			if target.ServerID == serverID || (target.HAProxy != nil && target.HAProxy.ServerID == serverID) {
				return true, nil
			}
		}
	}
	return false, nil
}
