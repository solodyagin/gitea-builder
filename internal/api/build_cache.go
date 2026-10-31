package api

import (
	"errors"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gitea-builder/internal/buildcache"
	"gitea-builder/internal/storage"
)

// clearProjectCache разрешает владельцу и администратору удалить свободный кэш проекта.
func (serverAPI *API) clearProjectCache(requestContext *gin.Context) {
	projectID, ok := id(requestContext, "id")
	if !ok {
		return
	}
	serverAPI.serversMu.Lock()
	defer serverAPI.serversMu.Unlock()
	var user storage.User
	if err := serverAPI.DB.WithContext(requestContext.Request.Context()).First(&user, currentUser(requestContext).ID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(requestContext, 401, "user no longer exists")
		} else {
			dbError(requestContext, err)
		}
		return
	}
	var project storage.Project
	if err := serverAPI.DB.WithContext(requestContext.Request.Context()).First(&project, projectID).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	if !manages(user, project) {
		fail(requestContext, 403, "project management not permitted")
		return
	}
	if serverAPI.Cache == nil {
		fail(requestContext, 503, "cache service unavailable")
		return
	}
	if err := serverAPI.Cache.Clear(requestContext.Request.Context(), projectID); err != nil {
		if errors.Is(err, buildcache.ErrBusy) {
			fail(requestContext, 409, "Кэш используется сборкой. Повторите после её завершения.")
		} else {
			fail(requestContext, 503, "Не удалось очистить кэш. Повторите позже.")
		}
		return
	}
	requestContext.Status(204)
}
