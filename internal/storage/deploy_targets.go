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
	Proxies []ResolvedHAProxy
}

// ResolvedHAProxy хранит параметры прокси и закрытые SSH-реквизиты на время задания.
type ResolvedHAProxy struct {
	Target  HAProxyTarget
	Project Project
}

// HAProxies возвращает список прокси, включая прежнюю одиночную настройку.
func (target DeployTarget) HAProxies() []HAProxyTarget {
	if len(target.HAProxyTargets) > 0 {
		return target.HAProxyTargets
	}
	if target.HAProxy != nil {
		return []HAProxyTarget{*target.HAProxy}
	}
	return nil
}

// HAProxies возвращает разрешённые прокси, поддерживая прежние планы деплоя.
func (target ResolvedTarget) HAProxies() []ResolvedHAProxy {
	if len(target.Proxies) > 0 {
		return target.Proxies
	}
	if target.Target.HAProxy != nil {
		return []ResolvedHAProxy{{Target: *target.Target.HAProxy, Project: target.Proxy}}
	}
	return nil
}

// IgnoreErrorsEnabled возвращает индивидуальную политику или прежнюю настройку проекта.
func (target HAProxyTarget) IgnoreErrorsEnabled(projectDefault bool) bool {
	if target.IgnoreErrors != nil {
		return *target.IgnoreErrors
	}
	return projectDefault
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
		destination.IgnoreHAProxyErrors = project.IgnoreHAProxyErrors
		resolvedTarget := ResolvedTarget{Target: target, Project: destination}
		if target.HAProxy != nil && len(target.HAProxyTargets) > 0 {
			return nil, errors.New("use either haproxy or haproxy_targets")
		}
		for _, proxyTarget := range target.HAProxies() {
			if !path.IsAbs(proxyTarget.Socket) || path.Clean(proxyTarget.Socket) != proxyTarget.Socket || proxyTarget.Socket == "/" || strings.ContainsAny(proxyTarget.Socket, "\x00\r\n,\\") || !token.MatchString(proxyTarget.Backend) || !token.MatchString(proxyTarget.Server) || proxyTarget.WaitSeconds < 0 || proxyTarget.WaitSeconds > 300 {
				return nil, errors.New("invalid HAProxy socket, backend, server or wait (0–300 seconds)")
			}
			proxy, err := resolve(proxyTarget.ServerID)
			if err != nil {
				return nil, err
			}
			resolvedTarget.Proxies = append(resolvedTarget.Proxies, ResolvedHAProxy{Target: proxyTarget, Project: proxy})
			if target.HAProxy != nil {
				resolvedTarget.Proxy = proxy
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
			if target.ServerID == serverID {
				return true, nil
			}
			for _, proxy := range target.HAProxies() {
				if proxy.ServerID == serverID {
					return true, nil
				}
			}
		}
	}
	return false, nil
}
