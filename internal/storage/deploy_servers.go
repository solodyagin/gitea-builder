package storage

import (
	"errors"

	"gorm.io/gorm"
)

// ResolveDeployServer фиксирует настройки сервера в начале сборки,
// чтобы редактирование каталога не меняло назначение текущего деплоя.
func ResolveDeployServer(db *gorm.DB, project *Project) error {
	if project.DeployServerID == nil {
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
	project.DeployHost = server.Host
	project.DeployPort = server.Port
	project.DeployUser = server.User
	project.SSHKey = server.SSHKey
	project.ServerHostKey = server.HostKey
	return nil
}
