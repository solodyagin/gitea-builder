package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm/clause"

	"gitea-builder/internal/auth"
	"gitea-builder/internal/storage"
)

// publication показывает настройки без хеша и исходного токена.
func (serverAPI *API) publication(requestContext *gin.Context) {
	project, ok := serverAPI.managedProject(requestContext)
	if !ok {
		return
	}
	var settings storage.ArtifactPublication
	if err := serverAPI.DB.WithContext(requestContext.Request.Context()).Where("project_id = ?", project.ID).Find(&settings).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	requestContext.JSON(200, gin.H{"enabled": settings.Enabled, "path": settings.Path, "environment": settings.Environment, "has_token": settings.TokenHash != ""})
}

// savePublication сохраняет только параметры файла, не перезаписывая параллельный отзыв токена.
func (serverAPI *API) savePublication(requestContext *gin.Context) {
	var settings storage.ArtifactPublication
	if requestContext.ShouldBindJSON(&settings) != nil {
		fail(requestContext, 400, "invalid publication settings")
		return
	}
	serverAPI.serversMu.Lock()
	defer serverAPI.serversMu.Unlock()
	project, ok := serverAPI.managedProject(requestContext)
	if !ok {
		return
	}
	settings.ProjectID = project.ID
	if (settings.Enabled || settings.Path != "") && !safeArtifactPath(settings.Path) {
		fail(requestContext, 400, "invalid artifact path")
		return
	}
	if (project.Environments == nil && settings.Environment != "") || (project.Environments != nil && settings.Environment != "staging" && settings.Environment != "production") {
		fail(requestContext, 400, "invalid publication environment")
		return
	}
	err := serverAPI.DB.WithContext(requestContext.Request.Context()).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "project_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"enabled", "path", "environment"}),
	}).Create(&settings).Error
	if err != nil {
		dbError(requestContext, err)
		return
	}
	requestContext.Status(204)
}

// publicationDigest вычисляет отпечаток случайного 256-битного токена.
func publicationDigest(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

// publicationToken заменяет единственный токен проекта либо отзывает его без изменения ссылки.
func (serverAPI *API) publicationToken(requestContext *gin.Context) {
	project, ok := serverAPI.managedProject(requestContext)
	if !ok {
		return
	}
	var token, digest string
	if requestContext.Request.Method == http.MethodPost {
		token = auth.Random()
		digest = publicationDigest(token)
	}
	result := serverAPI.DB.WithContext(requestContext.Request.Context()).Model(&storage.ArtifactPublication{}).Where("project_id = ?", project.ID).Update("token_hash", digest)
	if result.Error != nil {
		dbError(requestContext, result.Error)
		return
	}
	if result.RowsAffected == 0 {
		fail(requestContext, 409, "save publication settings first")
		return
	}
	if token == "" {
		requestContext.Status(204)
		return
	}
	requestContext.JSON(200, gin.H{"token": token})
}

// authorizedPublication проверяет токен в пределах проекта и совместимость с текущим режимом окружений.
func (serverAPI *API) authorizedPublication(requestContext *gin.Context, projectID uint, digest string) (storage.ArtifactPublication, bool) {
	var settings storage.ArtifactPublication
	result := serverAPI.DB.WithContext(requestContext.Request.Context()).Joins("JOIN projects ON projects.id = artifact_publications.project_id").
		Where("project_id = ? AND enabled = ?", projectID, true).
		Where("(projects.environments IS NULL AND environment = '') OR (projects.environments IS NOT NULL AND environment IN ('staging','production'))").Find(&settings)
	if result.Error != nil {
		dbError(requestContext, result.Error)
		return settings, false
	}
	if subtle.ConstantTimeCompare([]byte(settings.TokenHash), []byte(digest)) != 1 {
		requestContext.Header("WWW-Authenticate", "Bearer")
		fail(requestContext, 401, "unauthorized")
		return settings, false
	}
	return settings, true
}

// latestArtifact выбирает последнюю успешную версию в порядке, используемом очисткой хранилища.
func (serverAPI *API) latestArtifact(requestContext *gin.Context) {
	requestContext.Header("Cache-Control", "no-store")
	projectID, ok := id(requestContext, "id")
	if !ok {
		return
	}
	token, found := strings.CutPrefix(requestContext.GetHeader("Authorization"), "Bearer ")
	if !found || len(token) != 64 {
		requestContext.Header("WWW-Authenticate", "Bearer")
		fail(requestContext, 401, "unauthorized")
		return
	}
	digest := publicationDigest(token)
	// Отклоняем неверные токены до общего барьера, затем учитываем отзыв за время ожидания.
	if _, allowed := serverAPI.authorizedPublication(requestContext, projectID, digest); !allowed {
		return
	}
	serverAPI.serveArtifacts(requestContext, true, false, func() (storage.Build, string, bool) {
		var build storage.Build
		settings, allowed := serverAPI.authorizedPublication(requestContext, projectID, digest)
		if !allowed {
			return build, "", false
		}
		err := serverAPI.DB.WithContext(requestContext.Request.Context()).Preload("Steps").
			Where("project_id = ? AND environment = ? AND status = ?", projectID, settings.Environment, "success").
			Order("COALESCE(finished_at, queued_at) DESC NULLS LAST, id DESC").Take(&build).Error
		if err != nil {
			dbError(requestContext, err)
			return build, "", false
		}
		return build, settings.Path, true
	})
}
