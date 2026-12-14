package api

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

// currentUser извлекает пользователя, установленного middleware аутентификации.
func currentUser(requestContext *gin.Context) storage.User {
	return requestContext.MustGet("user").(storage.User)
}

// visibleProjects ограничивает запрос общими проектами и проектами пользователя.
func visibleProjects(db *gorm.DB, user storage.User) *gorm.DB {
	if user.Role == "admin" {
		return db
	}
	return db.Where("owner_id IS NULL OR owner_id = ?", user.ID)
}

// visibleBuilds ограничивает запрос сборками видимых пользователю проектов.
func (serverAPI *API) visibleBuilds(user storage.User) *gorm.DB {
	if user.Role == "admin" {
		return serverAPI.DB
	}
	return serverAPI.DB.Where("project_id IN (?)", visibleProjects(serverAPI.DB.Model(&storage.Project{}), user).Select("id"))
}

// owns проверяет принадлежность личного проекта пользователю.
func owns(user storage.User, project storage.Project) bool {
	return project.OwnerID != nil && *project.OwnerID == user.ID
}

// manages проверяет права администратора или владельца проекта.
func manages(user storage.User, project storage.Project) bool {
	return user.Role == "admin" || owns(user, project)
}

// canRun проверяет право запуска сборок личного или общего проекта.
func canRun(user storage.User, project storage.Project) bool {
	return manages(user, project) || (project.OwnerID == nil && storage.CanDevelop(user.Role))
}

// cancellationRights возвращает права на отмену ожидающих и остановку выполняющихся сборок.
func cancellationRights(user storage.User, project storage.Project) (bool, bool) {
	if manages(user, project) {
		return true, true
	}
	if project.OwnerID != nil {
		return false, false
	}
	return storage.CanDevelop(user.Role), storage.CanDevelop(user.Role)
}

// accessibleBuild загружает сборку с проектом и шагами в пределах видимости пользователя.
func (serverAPI *API) accessibleBuild(requestContext *gin.Context, buildID uint) (storage.Build, bool) {
	var build storage.Build
	if err := preload(serverAPI.visibleBuilds(currentUser(requestContext))).First(&build, buildID).Error; err != nil {
		dbError(requestContext, err)
		return build, false
	}
	return build, true
}

// buildCancellationRights сохраняет правила очереди, ограничивая отмену production владельцем проекта и администратором.
func buildCancellationRights(user storage.User, build storage.Build) (bool, bool) {
	if build.Environment == "production" && !manages(user, build.Project) {
		return false, false
	}
	return cancellationRights(user, build.Project)
}

// managedProject ограничивает доступ к настройкам администратором или владельцем проекта.
func (serverAPI *API) managedProject(requestContext *gin.Context) (storage.Project, bool) {
	projectID, ok := id(requestContext, "id")
	if !ok {
		return storage.Project{}, false
	}
	var project storage.Project
	if err := visibleProjects(serverAPI.DB.WithContext(requestContext.Request.Context()), currentUser(requestContext)).First(&project, projectID).Error; err != nil {
		dbError(requestContext, err)
		return project, false
	}
	requestContext.Set("audit_project_id", project.ID)
	if !manages(currentUser(requestContext), project) {
		fail(requestContext, 403, "project management not permitted")
		return project, false
	}
	requestContext.Header("Cache-Control", "no-store")
	return project, true
}
