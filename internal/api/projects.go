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

// ValidateProject проверяет параметры проекта и заполняет значения по умолчанию.
func ValidateProject(project *storage.Project) error {
	if err := storage.ValidateHealthCheck(project.HealthCheck); err != nil {
		return err
	}
	if strings.TrimSpace(project.Name) == "" {
		return errors.New("name required")
	}
	repositoryURL, err := url.Parse(project.RepoURL)
	if err != nil || repositoryURL.Host == "" || (repositoryURL.Scheme != "https" && repositoryURL.Scheme != "http") || repositoryURL.User != nil {
		return errors.New("repo_url must be HTTP(S) without embedded credentials")
	}
	if project.TargetBranch == "" {
		project.TargetBranch = "main"
	}
	if strings.HasPrefix(project.TargetBranch, "-") || strings.ContainsAny(project.TargetBranch, " \n\r\x00~^:?*[\\") || strings.Contains(project.TargetBranch, "..") {
		return errors.New("invalid branch")
	}
	if project.BuildCommand == "" {
		project.BuildCommand = "make clean && make all"
	}
	if project.ArtifactGlob == "" {
		project.ArtifactGlob = "*"
	}
	if _, err := path.Match(project.ArtifactGlob, "test"); err != nil {
		return err
	}
	if project.S3Target != nil {
		return storage.ValidateS3Prefix(project.DeployPath)
	}
	if project.DeployPort == 0 {
		project.DeployPort = 22
	}
	if project.DeployPort < 1 || project.DeployPort > 65535 {
		return errors.New("invalid SSH port")
	}
	if project.DeployHost != "" {
		if project.DeployUser == "" || !path.IsAbs(project.DeployPath) || path.Clean(project.DeployPath) == "/" || strings.Contains(project.DeployPath, "\x00") {
			return errors.New("deploy user and absolute non-root path required")
		}
		if !regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.@-]*$`).MatchString(project.ServiceName) {
			return errors.New("invalid systemd service name")
		}
	}
	return nil
}

// projects возвращает проекты, видимые текущему пользователю.
func (serverAPI *API) projects(requestContext *gin.Context) {
	var projects []storage.Project
	if err := visibleProjects(serverAPI.DB, currentUser(requestContext)).Order("name").Find(&projects).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	requestContext.JSON(200, gin.H{"items": projects})
}

// saveProject проверяет права и настройки проекта, шифрует секреты и сохраняет изменения.
func (serverAPI *API) saveProject(requestContext *gin.Context) {
	serverAPI.serversMu.Lock()
	defer serverAPI.serversMu.Unlock()
	project := storage.Project{}
	create := requestContext.Param("id") == ""
	user := currentUser(requestContext)
	if create && user.Role != "admin" && !user.CanCreateProjects {
		fail(requestContext, 403, "project creation not permitted")
		return
	}
	if !create {
		projectID, ok := id(requestContext, "id")
		if !ok {
			return
		}
		if err := serverAPI.DB.First(&project, projectID).Error; err != nil {
			dbError(requestContext, err)
			return
		}
	}
	if !create && !manages(user, project) {
		fail(requestContext, 403, "project management not permitted")
		return
	}
	var fields map[string]json.RawMessage
	if requestContext.ShouldBindJSON(&fields) != nil {
		fail(requestContext, 400, "invalid project")
		return
	}
	allowed := map[string]bool{"id": true, "created_at": true, "owner_id": true, "deploy_server_id": true, "deploy_targets": true, "health_check": true, "auto_rollback": true, "name": true, "repo_url": true, "webhook_secret": true, "target_branch": true, "deploy_host": true, "deploy_port": true, "deploy_user": true, "deploy_path": true, "service_name": true, "build_command": true, "artifact_glob": true, "ssh_key": true, "rootless": true}
	for key := range fields {
		if !allowed[key] {
			fail(requestContext, 400, "unknown project field: "+key)
			return
		}
	}
	delete(fields, "id")
	delete(fields, "created_at")
	// Project visibility is fixed at creation. Ownership cannot be forged or changed by PATCH.
	if !create || user.Role != "admin" {
		delete(fields, "owner_id")
	}
	if create && user.Role != "admin" {
		project.OwnerID = &user.ID
	}
	secret, key := "", ""
	if rawField, ok := fields["webhook_secret"]; ok {
		if json.Unmarshal(rawField, &secret) != nil {
			fail(requestContext, 400, "invalid secret")
			return
		}
		delete(fields, "webhook_secret")
	}
	if rawField, ok := fields["ssh_key"]; ok {
		if json.Unmarshal(rawField, &key) != nil {
			fail(requestContext, 400, "invalid key")
			return
		}
		delete(fields, "ssh_key")
	}
	encodedFields, _ := json.Marshal(fields)
	if err := json.Unmarshal(encodedFields, &project); err != nil {
		fail(requestContext, 400, err.Error())
		return
	}
	if create && project.OwnerID != nil {
		var owner storage.User
		if serverAPI.DB.First(&owner, *project.OwnerID).Error != nil {
			fail(requestContext, 400, "invalid owner")
			return
		}
	}
	if user.Role != "admin" && len(project.DeployTargets) == 0 && project.DeployServerID == nil && project.DeployHost != "" && project.SSHKey == "" && key == "" {
		fail(requestContext, 400, "personal deployments require a project SSH key")
		return
	}
	if len(project.DeployTargets) > 0 {
		if _, err := storage.ResolveDeployTargets(serverAPI.DB, project); err != nil {
			if errors.Is(err, storage.ErrTargetForbidden) {
				fail(requestContext, 403, err.Error())
			} else {
				fail(requestContext, 400, err.Error())
			}
			return
		}
		// Explicit targets replace the legacy destination.
		project.DeployServerID = nil
		project.DeployHost = ""
		project.DeployUser = ""
		project.SSHKey = ""
		key = ""
	}
	validationProject := project
	if project.DeployServerID != nil {
		var server storage.DeployServer
		if serverAPI.DB.First(&server, *project.DeployServerID).Error != nil {
			fail(requestContext, 400, "unknown deploy server")
			return
		}
		if project.OwnerID != nil && !server.AllowPersonalProjects {
			fail(requestContext, 403, "server is not available for personal projects")
			return
		}
		if server.Kind == "s3" {
			validationProject.S3Target = &server
		}
		validationProject.DeployHost = server.Host
		validationProject.DeployPort = server.Port
		validationProject.DeployUser = server.User
	}
	if err := ValidateProject(&validationProject); err != nil {
		fail(requestContext, 400, err.Error())
		return
	}
	project.TargetBranch = validationProject.TargetBranch
	project.BuildCommand = validationProject.BuildCommand
	project.ArtifactGlob = validationProject.ArtifactGlob
	if project.DeployServerID == nil {
		project.DeployPort = validationProject.DeployPort
	} else {
		// Connection credentials come exclusively from the selected server.
		project.DeployHost = ""
		project.DeployPort = 22
		project.DeployUser = ""
		project.SSHKey = ""
		key = ""
	}
	var err error
	if secret != "" {
		if len(secret) < 16 {
			fail(requestContext, 400, "webhook secret must be at least 16 characters")
			return
		}
		project.WebhookSecret, err = storage.Encrypt(serverAPI.Config.SecretKey, secret)
		if err != nil {
			dbError(requestContext, err)
			return
		}
	}
	if create && project.WebhookSecret == "" {
		fail(requestContext, 400, "webhook_secret required")
		return
	}
	if key != "" {
		project.SSHKey, err = storage.Encrypt(serverAPI.Config.SecretKey, key)
		if err != nil {
			dbError(requestContext, err)
			return
		}
	}
	if project.DeployTargets == nil {
		project.DeployTargets = []storage.DeployTarget{}
	}
	if create {
		err = serverAPI.DB.Create(&project).Error
	} else {
		err = serverAPI.DB.Save(&project).Error
	}
	if err != nil {
		fail(requestContext, 409, "project could not be saved (check unique name)")
		return
	}
	requestContext.JSON(200, project)
}

// deleteProject удаляет доступный для управления проект, сохраняя историю его сборок.
func (serverAPI *API) deleteProject(requestContext *gin.Context) {
	projectID, ok := id(requestContext, "id")
	if !ok {
		return
	}
	var project storage.Project
	if err := serverAPI.DB.First(&project, projectID).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	if !manages(currentUser(requestContext), project) {
		fail(requestContext, 403, "project management not permitted")
		return
	}
	result := serverAPI.DB.Delete(&storage.Project{}, projectID)
	if result.Error != nil {
		fail(requestContext, 409, "project has builds; preserve its history")
		return
	}
	if result.RowsAffected == 0 {
		fail(requestContext, 404, "not found")
		return
	}
	requestContext.Status(204)
}
