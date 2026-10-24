package storage

import "errors"

// EnvironmentConfig задаёт независимый план SSH-деплоя и проверки готовности окружения.
type EnvironmentConfig struct {
	DeployTargets []DeployTarget `json:"deploy_targets"`
	HealthCheck   *HealthCheck   `json:"health_check"`
	AutoRollback  bool           `json:"auto_rollback"`
}

// Environments включает staging для сборок и production для продвижения проверенных артефактов.
type Environments struct {
	Staging    EnvironmentConfig `json:"staging"`
	Production EnvironmentConfig `json:"production"`
}

// ProjectForEnvironment выбирает назначения, сохраняя общие исходники и секреты проекта; неизвестные окружения запрещены.
func ProjectForEnvironment(project Project, environment string) (Project, error) {
	if project.Environments == nil {
		if environment != "" {
			return Project{}, errors.New("project environment unavailable")
		}
		return project, nil
	}
	var configuration EnvironmentConfig
	switch environment {
	case "staging":
		configuration = project.Environments.Staging
	case "production":
		configuration = project.Environments.Production
	default:
		return Project{}, errors.New("environment must be staging or production")
	}
	if len(configuration.DeployTargets) == 0 {
		return Project{}, errors.New("each environment requires SSH deployment targets")
	}
	if err := ValidateHealthCheck(configuration.HealthCheck); err != nil {
		return Project{}, err
	}
	project.DeployTargets = configuration.DeployTargets
	project.HealthCheck = configuration.HealthCheck
	project.AutoRollback = configuration.AutoRollback
	project.DeployServerID = nil
	project.DeployHost, project.DeployUser, project.SSHKey, project.ServerHostKey = "", "", "", ""
	project.S3Target = nil
	return project, nil
}

// ValidateReleaseOperation запрещает сборку непосредственно в production и перенос отката между окружениями.
func ValidateReleaseOperation(build Build, source *Release) error {
	if source == nil {
		if build.Promotion || build.Environment == "production" {
			return errors.New("production requires promotion of a staging release")
		}
		return nil
	}
	if build.Promotion {
		if source.Environment != "staging" || build.Environment != "production" {
			return errors.New("only staging releases can be promoted to production")
		}
	} else if source.Environment != build.Environment {
		return errors.New("rollback must stay in its original environment")
	}
	return nil
}
