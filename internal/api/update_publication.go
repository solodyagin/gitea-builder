package api

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gitea-builder/internal/storage"
	"gitea-builder/internal/updates"
)

type updateSettingsInput struct {
	Enabled         bool   `json:"enabled"`
	Environment     string `json:"environment"`
	BaseURL         string `json:"base_url"`
	LinuxBinary     string `json:"linux_binary"`
	LinuxMetadata   string `json:"linux_metadata"`
	WindowsBinary   string `json:"windows_binary"`
	WindowsMetadata string `json:"windows_metadata"`
}

// updatePublication возвращает только несекретные настройки и постоянные ссылки владельцу проекта.
func (serverAPI *API) updatePublication(ctx *gin.Context) {
	project, ok := serverAPI.managedProject(ctx)
	if !ok {
		return
	}
	var settings storage.UpdatePublication
	if err := serverAPI.DB.Omit("private_key").Where("project_id = ?", project.ID).Find(&settings).Error; err != nil {
		dbError(ctx, err)
		return
	}
	settings.ProjectID = project.ID
	links := map[string]string{}
	if updates.ValidBase(settings.BaseURL) {
		for _, platform := range []string{"linux-amd64", "windows-amd64"} {
			links[platform] = updates.ChannelURL(settings, platform)
		}
	}
	ctx.Header("Cache-Control", "no-store")
	ctx.JSON(200, gin.H{"settings": settings, "links": links})
}

// saveUpdatePublication сохраняет настройки отдельно от ключа и сбрасывает прежнюю публикацию.
func (serverAPI *API) saveUpdatePublication(ctx *gin.Context) {
	var input updateSettingsInput
	if ctx.ShouldBindJSON(&input) != nil {
		fail(ctx, 400, "invalid update publication settings")
		return
	}
	input.BaseURL = strings.TrimRight(input.BaseURL, "/")
	serverAPI.serversMu.Lock()
	defer serverAPI.serversMu.Unlock()
	serverAPI.Queue.Assets.Lock()
	defer serverAPI.Queue.Assets.Unlock()
	project, ok := serverAPI.managedProject(ctx)
	if !ok {
		return
	}
	if (project.Environments == nil && input.Environment != "") || (project.Environments != nil && input.Environment != "staging" && input.Environment != "production") {
		fail(ctx, 400, "invalid publication environment")
		return
	}
	if (input.Enabled || input.BaseURL != "") && !updates.ValidBase(input.BaseURL) {
		fail(ctx, 400, "invalid public HTTPS prefix")
		return
	}
	names := []string{input.LinuxBinary, input.LinuxMetadata, input.WindowsBinary, input.WindowsMetadata}
	seen := map[string]bool{}
	for _, name := range names {
		if (input.Enabled || name != "") && (!updates.SafePath(name) || seen[name]) {
			fail(ctx, 400, "invalid or duplicate update artifact path")
			return
		}
		seen[name] = true
	}
	err := serverAPI.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&storage.UpdatePublication{ProjectID: project.ID, Revision: 1}).Error; err != nil {
			return err
		}
		var current storage.UpdatePublication
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("project_id = ?", project.ID).Take(&current).Error; err != nil {
			return err
		}
		if input.Enabled && current.KeyID == "" {
			return errors.New("missing signing key")
		}
		existing := updateSettingsInput{Enabled: current.Enabled, Environment: current.Environment, BaseURL: current.BaseURL, LinuxBinary: current.LinuxBinary, LinuxMetadata: current.LinuxMetadata, WindowsBinary: current.WindowsBinary, WindowsMetadata: current.WindowsMetadata}
		if existing == input {
			return nil
		}
		return tx.Model(&current).Updates(map[string]any{"enabled": input.Enabled, "environment": input.Environment, "base_url": input.BaseURL, "linux_binary": input.LinuxBinary, "linux_metadata": input.LinuxMetadata, "windows_binary": input.WindowsBinary, "windows_metadata": input.WindowsMetadata, "revision": current.Revision + 1, "active_build_id": nil, "last_error": ""}).Error
	})
	if err != nil {
		fail(ctx, 409, "cannot save publication; a signing key is required before enabling")
		return
	}
	ctx.Status(204)
}

// updatePublicationKey создаёт либо заменяет ключ только после подтверждения администратором.
func (serverAPI *API) updatePublicationKey(ctx *gin.Context) {
	var input struct {
		Confirm bool `json:"confirm"`
	}
	if ctx.ShouldBindJSON(&input) != nil || !input.Confirm {
		fail(ctx, 400, "explicit key creation or replacement confirmation required")
		return
	}
	serverAPI.serversMu.Lock()
	defer serverAPI.serversMu.Unlock()
	serverAPI.Queue.Assets.Lock()
	defer serverAPI.Queue.Assets.Unlock()
	project, ok := serverAPI.managedProject(ctx)
	if !ok {
		return
	}
	keyID, public, encrypted, err := updates.GenerateKey(serverAPI.Config.SecretKey, project.ID)
	if err != nil {
		fail(ctx, 500, "cannot generate signing key")
		return
	}
	err = serverAPI.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&storage.UpdatePublication{ProjectID: project.ID, Revision: 1}).Error; err != nil {
			return err
		}
		return tx.Model(&storage.UpdatePublication{}).Where("project_id = ?", project.ID).Updates(map[string]any{"key_id": keyID, "public_key": public, "private_key": encrypted, "enabled": false, "active_build_id": nil, "revision": gorm.Expr("revision + 1"), "last_error": ""}).Error
	})
	if err != nil {
		dbError(ctx, err)
		return
	}
	ctx.Status(204)
}

// updatePublicKey скачивает открытый PKIX PEM без раскрытия закрытого ключа.
func (serverAPI *API) updatePublicKey(ctx *gin.Context) {
	project, ok := serverAPI.managedProject(ctx)
	if !ok {
		return
	}
	var settings storage.UpdatePublication
	if err := serverAPI.DB.Select("public_key").Where("project_id = ? AND key_id <> ''", project.ID).Take(&settings).Error; err != nil {
		dbError(ctx, err)
		return
	}
	ctx.Header("Cache-Control", "no-store")
	ctx.Header("Content-Disposition", `attachment; filename="release-public.pem"`)
	ctx.Data(200, "application/x-pem-file", []byte(settings.PublicKey))
}

// publicUpdate выдаёт только зарегистрированные комплекты включённой публикации.
func (serverAPI *API) publicUpdate(ctx *gin.Context) {
	ctx.Header("Cache-Control", "no-store")
	projectID, ok := id(ctx, "id")
	if !ok {
		return
	}
	platform := ctx.Param("platform")
	if platform != "linux-amd64" && platform != "windows-amd64" {
		fail(ctx, 404, "update unavailable")
		return
	}
	var data []byte
	var temporary *os.File
	contentType := "application/json"
	serverAPI.Queue.Assets.Lock()
	func() {
		defer serverAPI.Queue.Assets.Unlock()
		var settings storage.UpdatePublication
		err := serverAPI.DB.Omit("private_key").Joins("JOIN projects ON projects.id = update_publications.project_id").Where("project_id = ? AND enabled = ?", projectID, true).Where("(projects.environments IS NULL AND environment = '') OR (projects.environments IS NOT NULL AND environment IN ('staging','production'))").Take(&settings).Error
		if err != nil {
			fail(ctx, 404, "update unavailable")
			return
		}
		var bundle storage.UpdateBundle
		query := serverAPI.DB.Where("project_id = ? AND platform = ? AND revision = ? AND key_id = ?", projectID, platform, settings.Revision, settings.KeyID)
		binary := ctx.Param("sha256")
		if binary != "" {
			if !updates.ValidDigest(binary) {
				fail(ctx, 404, "update unavailable")
				return
			}
			query = query.Where("sha256 = ?", binary).Order("build_id DESC")
		} else {
			if settings.ActiveBuildID == nil {
				fail(ctx, 404, "update unavailable")
				return
			}
			query = query.Where("build_id = ?", *settings.ActiveBuildID)
		}
		if err := query.Take(&bundle).Error; err != nil {
			fail(ctx, 404, "update unavailable")
			return
		}
		var source storage.Build
		if err := serverAPI.DB.Where("id = ? AND project_id = ? AND artifacts_expired_at IS NULL", bundle.ArtifactBuildID, projectID).First(&source).Error; err != nil {
			fail(ctx, 410, "update artifacts expired")
			return
		}
		if binary == "" {
			data = bundle.Manifest
			if strings.HasSuffix(ctx.FullPath(), ".ed25519") {
				data = bundle.Signature
				contentType = "application/octet-stream"
			}
			return
		}
		root, err := updates.OpenRoot(serverAPI.Config.Builder.ArtifactsDir, bundle.ArtifactBuildID)
		if err != nil {
			fail(ctx, 404, "update unavailable")
			return
		}
		defer root.Close()
		// Снимок создаётся на диске под барьером; сеть не удерживает AssetGuard.
		temporary, err = os.CreateTemp("", "builder-update-*")
		if err != nil {
			fail(ctx, 500, "cannot prepare update download")
			return
		}
		digest, err := updates.CopyBinary(ctx.Request.Context(), root, bundle.BinaryPath, temporary)
		if err != nil || digest != binary {
			temporary.Close()
			os.Remove(temporary.Name())
			temporary = nil
			fail(ctx, 409, "update artifact unavailable or checksum mismatch")
			return
		}
		if _, err := temporary.Seek(0, 0); err != nil {
			temporary.Close()
			os.Remove(temporary.Name())
			temporary = nil
			fail(ctx, 500, "cannot prepare update download")
			return
		}
		contentType = "application/octet-stream"
	}()
	if temporary != nil {
		defer os.Remove(temporary.Name())
		defer temporary.Close()
		ctx.Header("Content-Type", contentType)
		http.ServeContent(ctx.Writer, ctx.Request, "", time.Time{}, temporary)
		return
	}
	if data == nil {
		return
	}
	ctx.Header("Content-Type", contentType)
	http.ServeContent(ctx.Writer, ctx.Request, "", time.Time{}, bytes.NewReader(data))
}
