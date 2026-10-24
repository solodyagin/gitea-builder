package api

import (
	"path/filepath"
	"strconv"

	"github.com/gin-gonic/gin"

	"gitea-builder/internal/storage"
)

// releases возвращает историю SSH-релизов только видимого пользователю проекта.
func (serverAPI *API) releases(requestContext *gin.Context) {
	projectID, ok := id(requestContext, "id")
	if !ok {
		return
	}
	var project storage.Project
	if err := visibleProjects(serverAPI.DB, currentUser(requestContext)).First(&project, projectID).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	var releases []storage.Release
	query := serverAPI.DB.Where("project_id = ?", projectID)
	if environment := requestContext.Query("environment"); environment != "" {
		if environment != "staging" && environment != "production" {
			fail(requestContext, 400, "invalid environment")
			return
		}
		query = query.Where("environment = ?", environment)
	}
	if cursor := requestContext.Query("cursor"); cursor != "" {
		identifier, err := strconv.ParseUint(cursor, 10, 64)
		if err != nil {
			fail(requestContext, 400, "invalid cursor")
			return
		}
		query = query.Where("id < ?", identifier)
	}
	limit := parseLimit(requestContext, 20, 100)
	if err := query.Order("id DESC").Limit(limit + 1).Find(&releases).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	next := ""
	if len(releases) > limit {
		releases = releases[:limit]
		next = strconv.FormatUint(uint64(releases[len(releases)-1].ID), 10)
	}
	requestContext.JSON(200, gin.H{"items": releases, "next_cursor": next})
}

// rollbackRelease ставит развёртывание сохранённых артефактов в общую очередь с правами запуска проекта.
// Назначения и контрольные суммы повторно проверяются исполнителем перед остановкой служб.
func (serverAPI *API) rollbackRelease(requestContext *gin.Context) {
	serverAPI.enqueueRelease(requestContext, false)
}

// promoteRelease продвигает успешный staging-релиз в production только владельцу проекта или администратору.
func (serverAPI *API) promoteRelease(requestContext *gin.Context) {
	serverAPI.enqueueRelease(requestContext, true)
}

// enqueueRelease проверяет права окружения и целостность артефактов перед атомарной постановкой в очередь.
func (serverAPI *API) enqueueRelease(requestContext *gin.Context, promotion bool) {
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
	if promotion {
		requestContext.Set("audit_environment", "production")
	}
	if !canRun(currentUser(requestContext), project) {
		fail(requestContext, 403, "deployment launch not permitted")
		return
	}
	if (promotion || release.Environment == "production") && !manages(currentUser(requestContext), project) {
		fail(requestContext, 403, "production deployment requires project management permission")
		return
	}
	operation := storage.Build{ProjectID: project.ID, Ref: project.TargetBranch, CommitSHA: release.CommitSHA, TriggeredBy: "rollback", SourceReleaseID: &release.ID, Environment: release.Environment, Promotion: promotion}
	if promotion {
		operation.Environment = "production"
		operation.TriggeredBy = "promotion"
	}
	selected, err := storage.ProjectForEnvironment(project, operation.Environment)
	if err == nil {
		err = storage.ValidateReleaseOperation(operation, &release)
	}
	if err == nil {
		_, err = storage.ResolveDeployTargets(serverAPI.DB, selected)
	}
	if err != nil {
		fail(requestContext, 409, err.Error())
		return
	}
	if release.Status != "success" || release.ArtifactsExpiredAt != nil || len(release.Targets) == 0 {
		fail(requestContext, 409, "only successful SSH releases can be deployed again")
		return
	}
	dir := filepath.Join(serverAPI.Config.Builder.ArtifactsDir, strconv.FormatUint(uint64(release.ArtifactBuildID), 10))
	if err := storage.VerifyArtifacts(dir, release.Artifacts); err != nil {
		fail(requestContext, 409, "release artifacts unavailable or checksums changed")
		return
	}
	build, duplicate, err := serverAPI.Queue.Enqueue(operation, true)
	if err != nil {
		fail(requestContext, 409, err.Error())
		return
	}
	auditBuild(requestContext, build, duplicate)
	requestContext.JSON(202, gin.H{"build_id": build.ID, "duplicate": duplicate})
}
