package storage

import (
	"errors"

	"gorm.io/gorm"
)

// Resolve once at build start so edits do not change the destination mid-deployment.
func ResolveDeployServer(db *gorm.DB, p *Project) error {
	if p.DeployServerID == nil {
		return nil
	}
	var s DeployServer
	if err := db.First(&s, *p.DeployServerID).Error; err != nil {
		return errors.New("deployment server unavailable")
	}
	if p.OwnerID != nil && !s.AllowPersonalProjects {
		return errors.New("deployment server is not available for personal projects")
	}
	if s.Kind == "s3" {
		p.S3Target = &s
		p.DeployHost = ""
		return nil
	}
	p.DeployHost = s.Host
	p.DeployPort = s.Port
	p.DeployUser = s.User
	p.SSHKey = s.SSHKey
	p.ServerHostKey = s.HostKey
	return nil
}
