package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gitea-builder/internal/auth"
	"gitea-builder/internal/storage"
)

var errZitadelAccess = errors.New("Zitadel account has no permitted role or is disabled; contact an administrator")

// identityUsername сохраняет читаемое имя, разрешая коллизии без объединения с существующей записью.
func identityUsername(transaction *gorm.DB, result auth.DeviceResult) (string, error) {
	digest := sha256.Sum256([]byte(result.Issuer + "\x00" + result.Subject))
	suffix := hex.EncodeToString(digest[:])
	base := strings.TrimSpace(result.Username)
	if base == "" {
		base = "zitadel-" + suffix[:16]
	}
	for len(base) > 70 {
		_, size := utf8.DecodeLastRuneInString(base)
		base = base[:len(base)-size]
	}
	for attempt := 0; ; attempt++ {
		candidate := base
		if attempt > 0 {
			candidate = fmt.Sprintf("%s-%s-%d", base, suffix[:12], attempt)
		}
		var count int64
		if err := transaction.Model(&storage.User{}).Where("username = ?", candidate).Count(&count).Error; err != nil {
			return "", err
		}
		if count == 0 {
			return candidate, nil
		}
	}
}

// provisionZitadel синхронизирует только проверенную внешнюю идентичность под общей блокировкой учётных записей.
func (serverAPI *API) provisionZitadel(requestContext *gin.Context, transaction *gorm.DB, result auth.DeviceResult) (storage.User, bool, error) {
	var user storage.User
	err := transaction.Where("zitadel_issuer = ? AND zitadel_subject = ?", result.Issuer, result.Subject).First(&user).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return user, false, err
	}
	var disabled int64
	if err := transaction.Model(&storage.DisabledZitadelIdentity{}).Where("issuer = ? AND subject = ?", result.Issuer, result.Subject).Count(&disabled).Error; err != nil {
		return user, false, err
	}
	permissions, allowed := serverAPI.Config.Zitadel.Permissions(result.Roles)
	if disabled > 0 || !allowed {
		if user.ID != 0 {
			if err := transaction.Model(&storage.Session{}).Where("user_id = ?", user.ID).Update("revoked", true).Error; err != nil {
				return user, false, err
			}
		}
		// Отказ возвращается отдельно, чтобы транзакция зафиксировала отзыв сессий.
		return user, false, nil
	}
	created := user.ID == 0
	if created {
		username, err := identityUsername(transaction, result)
		if err != nil {
			return user, false, err
		}
		user = storage.User{Username: username, ZitadelIssuer: result.Issuer, ZitadelSubject: result.Subject}
	}
	changed := user.Role != permissions.Role || user.CanCreateProjects != permissions.CanCreateProjects || user.CanStopSharedBuilds != permissions.CanStopSharedBuilds || user.CanCancelSharedTasks != permissions.CanCancelSharedTasks
	user.Role = permissions.Role
	user.CanCreateProjects = permissions.CanCreateProjects
	user.CanStopSharedBuilds = permissions.CanStopSharedBuilds
	user.CanCancelSharedTasks = permissions.CanCancelSharedTasks
	user.PasswordHash = ""
	if err := transaction.Save(&user).Error; err != nil {
		return user, false, err
	}
	if changed && !created {
		if err := transaction.Model(&storage.Session{}).Where("user_id = ?", user.ID).Update("revoked", true).Error; err != nil {
			return user, false, err
		}
	}
	if created || changed {
		action := "user.zitadel.sync"
		if created {
			action = "user.zitadel.create"
		}
		record := storage.AuditEvent{UserID: &user.ID, Username: user.Username, ActorType: "user", Action: action, ResourceType: "user", ResourceID: &user.ID, Outcome: "success", StatusCode: 200, IP: requestContext.ClientIP(), RequestID: requestContext.Writer.Header().Get("X-Request-ID"), Fields: []string{"role", "can_create_projects", "can_stop_shared_builds", "can_cancel_shared_tasks"}}
		if err := transaction.Create(&record).Error; err != nil {
			return user, false, err
		}
	}
	return user, true, nil
}

// transactionUser повторно проверяет сессию и пользователя после получения межпроцессной блокировки.
func transactionUser(requestContext *gin.Context, transaction *gorm.DB) (storage.User, error) {
	raw, present := requestContext.Get("claims")
	if !present {
		return storage.User{}, errors.New("session required")
	}
	claims := raw.(*auth.Claims)
	var session storage.Session
	if err := transaction.Where("id = ? AND user_id = ? AND revoked = ? AND expires_at > ?", claims.SessionID, claims.UserID, false, time.Now()).First(&session).Error; err != nil {
		return storage.User{}, err
	}
	var user storage.User
	err := transaction.First(&user, claims.UserID).Error
	return user, err
}
