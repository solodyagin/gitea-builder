package storage

import (
	"errors"

	"gorm.io/gorm"
)

// ResolveDeployServer фиксирует S3-назначение в начале сборки и запрещает одиночный SSH-деплой.
func ResolveDeployServer(db *gorm.DB, project *Project) error {
	if project.DeployServerID == nil {
		if project.DeployHost != "" {
			return errors.New("SSH deployments require deploy_targets")
		}
		return nil
	}
	var server DeployServer
	if err := db.First(&server, *project.DeployServerID).Error; err != nil {
		return errors.New("deployment server unavailable")
	}
	if project.OwnerID != nil && !server.AllowPersonalProjects {
		return errors.New("deployment server is not available for personal projects")
	}
	if server.Kind == "s3" {
		project.S3Target = &server
		project.DeployHost = ""
		return nil
	}
	return errors.New("SSH deployments require deploy_targets")
}
