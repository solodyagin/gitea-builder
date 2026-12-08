package api

import (
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

// ValidateProject проверяет параметры проекта и заполняет значения по умолчанию.
func ValidateProject(project *storage.Project) error {
	if project.Environments == nil && len(project.DeployTargets) == 0 {
		if err := storage.ValidateDeployCommands(project.PreStartCommand, project.RollbackCommand, project.CommandTimeoutSeconds, project.AutoRollback); err != nil {
			return err
		}
		if project.CommandTimeoutSeconds == 0 {
			project.CommandTimeoutSeconds = 300
		}
		if project.S3Target != nil && (project.PreStartCommand != "" || project.RollbackCommand != "") {
			return errors.New("deployment commands require SSH")
		}
	}
	if err := config.ValidateGoModuleSettings(project.GoProxy, project.GoNoProxy, project.GoNoSumDB); err != nil {
		return err
	}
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
	// Повторно читаем пользователя под блокировкой: удаление могло завершиться после JWT middleware.
	var user storage.User
	if err := serverAPI.DB.WithContext(requestContext.Request.Context()).First(&user, currentUser(requestContext).ID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(requestContext, 401, "user no longer exists")
		} else {
			dbError(requestContext, err)
		}
		return
	}
	if create && !storage.CanDevelop(user.Role) {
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
	allowed := map[string]bool{"id": true, "created_at": true, "owner_id": true, "deploy_server_id": true, "deploy_targets": true, "environments": true, "health_check": true, "auto_rollback": true, "ignore_haproxy_errors": true, "name": true, "icon": true, "repo_url": true, "webhook_secret": true, "target_branch": true, "deploy_host": true, "deploy_port": true, "deploy_user": true, "deploy_path": true, "service_name": true, "build_command": true, "pre_start_command": true, "rollback_command": true, "command_timeout_seconds": true, "go_proxy": true, "go_no_proxy": true, "go_no_sum_db": true, "artifact_glob": true, "git_username": true, "git_token": true, "clear_git_credentials": true, "ssh_key": true, "rootless": true}
	for key := range fields {
		if !allowed[key] {
			fail(requestContext, 400, "unknown project field: "+key)
			return
		}
	}
	if rawIcon, present := fields["icon"]; present {
		var icon string
		if strings.TrimSpace(string(rawIcon)) == "null" || json.Unmarshal(rawIcon, &icon) != nil {
			fail(requestContext, 400, "icon must be a string")
			return
		}
		normalized, err := normalizeProjectIcon(icon)
		if err != nil {
			fail(requestContext, 400, err.Error())
			return
		}
		project.Icon = normalized
		delete(fields, "icon")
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
	originalRepoURL := project.RepoURL
	var gitInput struct {
		Username string `json:"git_username"`
		Token    string `json:"git_token"`
		Clear    bool   `json:"clear_git_credentials"`
	}
	gitFields := map[string]json.RawMessage{}
	for _, field := range []string{"git_username", "git_token", "clear_git_credentials"} {
		if raw, exists := fields[field]; exists {
			gitFields[field] = raw
			delete(fields, field)
		}
	}
	gitJSON, _ := json.Marshal(gitFields)
	if json.Unmarshal(gitJSON, &gitInput) != nil {
		fail(requestContext, 400, "invalid Git credentials")
		return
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
	// Переданные цели и окружения заменяются целиком, без сохранения старых вложенных настроек.
	if _, exists := fields["deploy_targets"]; exists {
		project.DeployTargets = nil
	}
	if _, exists := fields["environments"]; exists {
		project.Environments = nil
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
	if project.Environments == nil && user.Role != "admin" && len(project.DeployTargets) == 0 && project.DeployServerID == nil && project.DeployHost != "" && project.SSHKey == "" && key == "" {
		fail(requestContext, 400, "personal deployments require a project SSH key")
		return
	}
	if project.Environments != nil {
		for _, environment := range []string{"staging", "production"} {
			selected, err := storage.ProjectForEnvironment(project, environment)
			if err == nil {
				_, err = storage.ResolveDeployTargets(serverAPI.DB, selected)
			}
			if err != nil {
				status := 400
				if errors.Is(err, storage.ErrTargetForbidden) {
					status = 403
				}
				fail(requestContext, status, environment+": "+err.Error())
				return
			}
		}
	}
	if project.Environments == nil && len(project.DeployTargets) > 0 {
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
	if project.Environments == nil && project.DeployServerID != nil {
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
	if project.Environments != nil {
		selected, err := storage.ProjectForEnvironment(project, "staging")
		if err != nil {
			fail(requestContext, 400, err.Error())
			return
		}
		validationProject = selected
	}
	if err := ValidateProject(&validationProject); err != nil {
		fail(requestContext, 400, err.Error())
		return
	}
	project.TargetBranch = validationProject.TargetBranch
	project.BuildCommand = validationProject.BuildCommand
	project.ArtifactGlob = validationProject.ArtifactGlob
	if project.CommandTimeoutSeconds == 0 {
		project.CommandTimeoutSeconds = 300
	}
	if project.Environments == nil && project.DeployServerID == nil {
		project.DeployPort = validationProject.DeployPort
	} else if project.Environments == nil {
		// Connection credentials come exclusively from the selected server.
		project.DeployHost = ""
		project.DeployPort = 22
		project.DeployUser = ""
		project.SSHKey = ""
		key = ""
	}
	if gitInput.Clear && (gitInput.Token != "" || gitInput.Username != "") {
		fail(requestContext, 400, "cannot replace and clear Git credentials together")
		return
	}
	if gitInput.Clear {
		project.GitCredentials = ""
	} else if gitInput.Token != "" {
		encrypted, err := storage.SealGitCredentials(serverAPI.Config.SecretKey, project.RepoURL, gitInput.Username, gitInput.Token)
		if err != nil {
			fail(requestContext, 400, "invalid Git credentials: username and token required, without line breaks")
			return
		}
		project.GitCredentials = encrypted
	} else if gitInput.Username != "" {
		fail(requestContext, 400, "git_token required when replacing Git credentials")
		return
	} else if project.GitCredentials != "" && originalRepoURL != project.RepoURL {
		fail(requestContext, 400, "replace or clear Git credentials when changing repo_url")
		return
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
	requestContext.Set("audit_resource_id", project.ID)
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
