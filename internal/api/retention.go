package api

import (
	"log/slog"

	"github.com/gin-gonic/gin"

	"gitea-builder/internal/storage"
)

// storageUsage возвращает администратору использование диска и безопасный предпросмотр текущей политики.
func (serverAPI *API) storageUsage(requestContext *gin.Context) {
	report, err := serverAPI.Storage.Cleanup(requestContext.Request.Context(), true)
	if err != nil {
		slog.Error("storage inventory failed", "error", err)
		fail(requestContext, 503, "storage inventory unavailable")
		return
	}
	requestContext.JSON(200, report)
}

// cleanupStorage запускает очистку только по явному dry_run:false; права администратора проверяет маршрут.
func (serverAPI *API) cleanupStorage(requestContext *gin.Context) {
	input := struct {
		DryRun *bool `json:"dry_run"`
	}{}
	if requestContext.ShouldBindJSON(&input) != nil {
		fail(requestContext, 400, "invalid cleanup request")
		return
	}
	dryRun := input.DryRun == nil || *input.DryRun
	if dryRun {
		requestContext.Set("audit_action", "storage.preview")
	}
	report, err := serverAPI.Storage.Cleanup(requestContext.Request.Context(), dryRun)
	if err != nil {
		slog.Error("storage cleanup failed", "error", err)
		fail(requestContext, 503, "storage cleanup incomplete; retry after checking storage")
		return
	}
	requestContext.JSON(200, report)
}

// pinRelease разрешает закрепление только администратору или владельцу видимого проекта.
func (serverAPI *API) pinRelease(requestContext *gin.Context) {
	releaseID, ok := id(requestContext, "id")
	if !ok {
		return
	}
	var release storage.Release
	query := serverAPI.DB.Where("project_id IN (?)", visibleProjects(serverAPI.DB.Model(&storage.Project{}), currentUser(requestContext)).Select("id"))
	if err := query.First(&release, releaseID).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	var project storage.Project
	if err := serverAPI.DB.First(&project, release.ProjectID).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	requestContext.Set("audit_project_id", project.ID)
	requestContext.Set("audit_environment", release.Environment)
	if !manages(currentUser(requestContext), project) {
		fail(requestContext, 403, "release management not permitted")
		return
	}
	var input struct {
		Pinned *bool `json:"pinned"`
	}
	if requestContext.ShouldBindJSON(&input) != nil || input.Pinned == nil {
		fail(requestContext, 400, "pinned boolean required")
		return
	}
	if !*input.Pinned {
		requestContext.Set("audit_action", "release.unpin")
	}
	if err := serverAPI.Storage.SetPinned(requestContext.Request.Context(), release.ID, *input.Pinned); err != nil {
		fail(requestContext, 409, "release artifacts unavailable or pin could not be saved")
		return
	}
	serverAPI.Hub.Publish(release.BuildID)
	requestContext.JSON(200, gin.H{"pinned": *input.Pinned})
}
