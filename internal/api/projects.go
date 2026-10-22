package api

import (
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"

	"gitea-builder/internal/storage"
)

func ValidateProject(p *storage.Project) error {
	if strings.TrimSpace(p.Name) == "" {
		return errors.New("name required")
	}
	u, e := url.Parse(p.RepoURL)
	if e != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return errors.New("repo_url must be HTTP(S) without embedded credentials")
	}
	if p.TargetBranch == "" {
		p.TargetBranch = "main"
	}
	if strings.HasPrefix(p.TargetBranch, "-") || strings.ContainsAny(p.TargetBranch, " \n\r\x00~^:?*[\\") || strings.Contains(p.TargetBranch, "..") {
		return errors.New("invalid branch")
	}
	if p.BuildCommand == "" {
		p.BuildCommand = "make clean && make all"
	}
	if p.ArtifactGlob == "" {
		p.ArtifactGlob = "*"
	}
	if _, e := path.Match(p.ArtifactGlob, "test"); e != nil {
		return e
	}
	if p.S3Target != nil {
		return storage.ValidateS3Prefix(p.DeployPath)
	}
	if p.DeployPort == 0 {
		p.DeployPort = 22
	}
	if p.DeployPort < 1 || p.DeployPort > 65535 {
		return errors.New("invalid SSH port")
	}
	if p.DeployHost != "" {
		if p.DeployUser == "" || !path.IsAbs(p.DeployPath) || path.Clean(p.DeployPath) == "/" || strings.Contains(p.DeployPath, "\x00") {
			return errors.New("deploy user and absolute non-root path required")
		}
		if !regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.@-]*$`).MatchString(p.ServiceName) {
			return errors.New("invalid systemd service name")
		}
	}
	return nil
}

func (a *API) projects(c *gin.Context) {
	var p []storage.Project
	if e := visibleProjects(a.DB, currentUser(c)).Order("name").Find(&p).Error; e != nil {
		dbError(c, e)
		return
	}
	c.JSON(200, gin.H{"items": p})
}

func (a *API) saveProject(c *gin.Context) {
	a.serversMu.Lock()
	defer a.serversMu.Unlock()
	p := storage.Project{}
	create := c.Param("id") == ""
	u := currentUser(c)
	if create && u.Role != "admin" && !u.CanCreateProjects {
		fail(c, 403, "project creation not permitted")
		return
	}
	if !create {
		pid, ok := id(c, "id")
		if !ok {
			return
		}
		if e := a.DB.First(&p, pid).Error; e != nil {
			dbError(c, e)
			return
		}
	}
	if !create && !manages(u, p) {
		fail(c, 403, "project management not permitted")
		return
	}
	var fields map[string]json.RawMessage
	if c.ShouldBindJSON(&fields) != nil {
		fail(c, 400, "invalid project")
		return
	}
	allowed := map[string]bool{"id": true, "created_at": true, "owner_id": true, "deploy_server_id": true, "name": true, "repo_url": true, "webhook_secret": true, "target_branch": true, "deploy_host": true, "deploy_port": true, "deploy_user": true, "deploy_path": true, "service_name": true, "build_command": true, "artifact_glob": true, "ssh_key": true, "rootless": true}
	for key := range fields {
		if !allowed[key] {
			fail(c, 400, "unknown project field: "+key)
			return
		}
	}
	delete(fields, "id")
	delete(fields, "created_at")
	// Project visibility is fixed at creation. Ownership cannot be forged or changed by PATCH.
	if !create || u.Role != "admin" {
		delete(fields, "owner_id")
	}
	if create && u.Role != "admin" {
		p.OwnerID = &u.ID
	}
	secret, key := "", ""
	if v, ok := fields["webhook_secret"]; ok {
		if json.Unmarshal(v, &secret) != nil {
			fail(c, 400, "invalid secret")
			return
		}
		delete(fields, "webhook_secret")
	}
	if v, ok := fields["ssh_key"]; ok {
		if json.Unmarshal(v, &key) != nil {
			fail(c, 400, "invalid key")
			return
		}
		delete(fields, "ssh_key")
	}
	b, _ := json.Marshal(fields)
	if e := json.Unmarshal(b, &p); e != nil {
		fail(c, 400, e.Error())
		return
	}
	if create && p.OwnerID != nil {
		var owner storage.User
		if a.DB.First(&owner, *p.OwnerID).Error != nil {
			fail(c, 400, "invalid owner")
			return
		}
	}
	if u.Role != "admin" && p.DeployServerID == nil && p.DeployHost != "" && p.SSHKey == "" && key == "" {
		fail(c, 400, "personal deployments require a project SSH key")
		return
	}
	validationProject := p
	if p.DeployServerID != nil {
		var server storage.DeployServer
		if a.DB.First(&server, *p.DeployServerID).Error != nil {
			fail(c, 400, "unknown deploy server")
			return
		}
		if p.OwnerID != nil && !server.AllowPersonalProjects {
			fail(c, 403, "server is not available for personal projects")
			return
		}
		if server.Kind == "s3" {
			validationProject.S3Target = &server
		}
		validationProject.DeployHost = server.Host
		validationProject.DeployPort = server.Port
		validationProject.DeployUser = server.User
	}
	if e := ValidateProject(&validationProject); e != nil {
		fail(c, 400, e.Error())
		return
	}
	p.TargetBranch = validationProject.TargetBranch
	p.BuildCommand = validationProject.BuildCommand
	p.ArtifactGlob = validationProject.ArtifactGlob
	if p.DeployServerID == nil {
		p.DeployPort = validationProject.DeployPort
	} else {
		// Connection credentials come exclusively from the selected server.
		p.DeployHost = ""
		p.DeployPort = 22
		p.DeployUser = ""
		p.SSHKey = ""
		key = ""
	}
	var e error
	if secret != "" {
		if len(secret) < 16 {
			fail(c, 400, "webhook secret must be at least 16 characters")
			return
		}
		p.WebhookSecret, e = storage.Encrypt(a.Config.SecretKey, secret)
		if e != nil {
			dbError(c, e)
			return
		}
	}
	if create && p.WebhookSecret == "" {
		fail(c, 400, "webhook_secret required")
		return
	}
	if key != "" {
		p.SSHKey, e = storage.Encrypt(a.Config.SecretKey, key)
		if e != nil {
			dbError(c, e)
			return
		}
	}
	if create {
		e = a.DB.Create(&p).Error
	} else {
		e = a.DB.Save(&p).Error
	}
	if e != nil {
		fail(c, 409, "project could not be saved (check unique name)")
		return
	}
	c.JSON(200, p)
}

func (a *API) deleteProject(c *gin.Context) {
	pid, ok := id(c, "id")
	if !ok {
		return
	}
	var p storage.Project
	if e := a.DB.First(&p, pid).Error; e != nil {
		dbError(c, e)
		return
	}
	if !manages(currentUser(c), p) {
		fail(c, 403, "project management not permitted")
		return
	}
	r := a.DB.Delete(&storage.Project{}, pid)
	if r.Error != nil {
		fail(c, 409, "project has builds; preserve its history")
		return
	}
	if r.RowsAffected == 0 {
		fail(c, 404, "not found")
		return
	}
	c.Status(204)
}
