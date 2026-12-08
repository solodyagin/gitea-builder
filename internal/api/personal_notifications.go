package api

import (
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gitea-builder/internal/notifications"
	"gitea-builder/internal/storage"
)

// personalTransaction согласует изменения профиля с удалением пользователей и проверкой уникальности адреса.
func (serverAPI *API) personalTransaction(requestContext *gin.Context, operation func(*gorm.DB, storage.User) error) error {
	return storage.UserTransaction(serverAPI.DB.WithContext(requestContext.Request.Context()), func(transaction *gorm.DB) error {
		var user storage.User
		if err := transaction.First(&user, currentUser(requestContext).ID).Error; err != nil {
			return err
		}
		return operation(transaction, user)
	})
}

// personalProfile возвращает только собственный адрес и настройки; статус SMTP не раскрывает его конфигурацию.
func (serverAPI *API) personalProfile(requestContext *gin.Context) {
	profile := notifications.DefaultProfile(currentUser(requestContext).ID)
	if err := serverAPI.DB.WithContext(requestContext.Request.Context()).Where("user_id = ?", profile.UserID).Find(&profile).Error; err != nil {
		personalNotificationError(requestContext, err)
		return
	}
	requestContext.Header("Cache-Control", "no-store")
	requestContext.JSON(200, gin.H{"profile": profile, "available": serverAPI.Config.Notifications.EmailEnabled()})
}

// validPersonalFilters ограничивает события и окружения известным словарём, исключая пустые и повторные значения.
func validPersonalFilters(events, environments []string) bool {
	if len(events) == 0 || len(events) > len(notifications.Events) || len(environments) == 0 || len(environments) > 3 {
		return false
	}
	for i, event := range events {
		if !slices.Contains(notifications.Events, event) || slices.Contains(events[:i], event) {
			return false
		}
	}
	for i, environment := range environments {
		if !slices.Contains([]string{"", "staging", "production"}, environment) || slices.Contains(environments[:i], environment) {
			return false
		}
	}
	return true
}

// savePersonalProfile сохраняет общий выключатель и фильтры без изменения подтверждённого адреса.
func (serverAPI *API) savePersonalProfile(requestContext *gin.Context) {
	var input struct {
		Enabled      bool     `json:"enabled"`
		Subscribed   bool     `json:"subscribed"`
		Events       []string `json:"events"`
		Environments []string `json:"environments"`
	}
	if requestContext.ShouldBindJSON(&input) != nil || !validPersonalFilters(input.Events, input.Environments) {
		fail(requestContext, 400, "invalid personal notification filters")
		return
	}
	err := serverAPI.personalTransaction(requestContext, func(transaction *gorm.DB, user storage.User) error {
		profile, err := notifications.Profile(transaction, user.ID)
		if err != nil {
			return err
		}
		if profile.Enabled == input.Enabled && profile.Subscribed == input.Subscribed && reflect.DeepEqual(profile.Events, input.Events) && reflect.DeepEqual(profile.Environments, input.Environments) {
			return nil
		}
		profile.AfterEventID, err = notifications.LatestEvent(transaction)
		if err != nil {
			return err
		}
		profile.Revision++
		profile.Enabled, profile.Subscribed, profile.Events, profile.Environments = input.Enabled, input.Subscribed, input.Events, input.Environments
		return transaction.Save(&profile).Error
	})
	if err != nil {
		personalNotificationError(requestContext, err)
		return
	}
	serverAPI.personalProfile(requestContext)
}

// requestEmail ограничивает частоту писем в БД; прежний подтверждённый адрес продолжает получать уведомления.
func (serverAPI *API) requestEmail(requestContext *gin.Context) {
	if !serverAPI.Config.Notifications.EmailEnabled() {
		fail(requestContext, 503, "personal email unavailable")
		return
	}
	var input struct {
		Email string `json:"email"`
	}
	if requestContext.ShouldBindJSON(&input) != nil {
		fail(requestContext, 400, "invalid email")
		return
	}
	email, err := notifications.NormalizeEmail(input.Email)
	if err != nil {
		fail(requestContext, 400, "invalid email")
		return
	}
	token, err := notifications.RandomToken()
	if err != nil {
		personalNotificationError(requestContext, err)
		return
	}
	limited := errors.New("verification rate limited")
	err = serverAPI.personalTransaction(requestContext, func(transaction *gorm.DB, user storage.User) error {
		profile, err := notifications.Profile(transaction, user.ID)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		if profile.VerificationSentAt != nil && now.Sub(*profile.VerificationSentAt) < time.Minute {
			return limited
		}
		if profile.VerificationWindow == nil || now.Sub(*profile.VerificationWindow) >= time.Hour {
			profile.VerificationWindow = &now
			profile.VerificationCount = 0
		}
		if profile.VerificationCount >= 5 {
			return limited
		}
		expires := now.Add(24 * time.Hour)
		profile.PendingEmail = email
		profile.VerificationHash = notifications.TokenHash(token)
		profile.VerificationExpiresAt = &expires
		profile.VerificationSentAt = &now
		profile.VerificationCount++
		return transaction.Save(&profile).Error
	})
	if errors.Is(err, limited) {
		fail(requestContext, 429, "verification rate limited; try later")
		return
	}
	if err != nil {
		personalNotificationError(requestContext, err)
		return
	}
	sender := notifications.New(serverAPI.DB, serverAPI.Config.Notifications)
	if sender.SendVerification(requestContext.Request.Context(), email, token) != nil {
		fail(requestContext, 502, "email delivery unavailable; try later")
		return
	}
	requestContext.JSON(202, gin.H{"status": "verification_sent"})
}

// confirmEmail меняет адрес атомарно; повторное открытие и старые токены не меняют профиль.
func (serverAPI *API) confirmEmail(requestContext *gin.Context) {
	var input struct {
		Token string `json:"token"`
	}
	if requestContext.ShouldBindJSON(&input) != nil || len(input.Token) != 43 {
		fail(requestContext, 400, "invalid or expired email token")
		return
	}
	err := storage.UserTransaction(serverAPI.DB.WithContext(requestContext.Request.Context()), func(transaction *gorm.DB) error {
		var profile storage.NotificationProfile
		if err := transaction.First(&profile, "verification_hash = ?", notifications.TokenHash(input.Token)).Error; err != nil {
			return notifications.ErrInvalidToken
		}
		if profile.VerificationExpiresAt == nil || !profile.VerificationExpiresAt.After(time.Now()) || profile.PendingEmail == "" {
			return notifications.ErrInvalidToken
		}
		var count int64
		if err := transaction.Model(&storage.NotificationProfile{}).Where("email = ? AND user_id <> ?", profile.PendingEmail, profile.UserID).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return notifications.ErrInvalidToken
		}
		profile.Email, profile.PendingEmail, profile.VerificationHash = profile.PendingEmail, "", ""
		profile.VerificationExpiresAt = nil
		profile.EmailVersion++
		profile.Revision++
		var err error
		profile.AfterEventID, err = notifications.LatestEvent(transaction)
		if err != nil {
			return err
		}
		return transaction.Save(&profile).Error
	})
	if err != nil {
		fail(requestContext, 400, "invalid or expired email token, or address unavailable")
		return
	}
	requestContext.JSON(200, gin.H{"status": "email_confirmed"})
}

// unsubscribeEmail принимает только явное подтверждение одного из двух вариантов отписки без входа.
func (serverAPI *API) unsubscribeEmail(requestContext *gin.Context) {
	var input struct {
		Token string `json:"token"`
		Scope string `json:"scope"`
	}
	if requestContext.ShouldBindJSON(&input) != nil || (input.Scope != "all" && input.Scope != "project") {
		fail(requestContext, 400, "invalid unsubscribe request")
		return
	}
	err := storage.UserTransaction(serverAPI.DB.WithContext(requestContext.Request.Context()), func(transaction *gorm.DB) error {
		return notifications.Unsubscribe(transaction, serverAPI.Config.SecretKey, input.Token, input.Scope)
	})
	if err != nil {
		fail(requestContext, 400, "invalid or expired email token")
		return
	}
	requestContext.JSON(200, gin.H{"status": "unsubscribed"})
}

// personalProject загружает доступный для просмотра проект без требования прав управления.
func (serverAPI *API) personalProject(requestContext *gin.Context) (storage.Project, bool) {
	projectID, ok := id(requestContext, "id")
	if !ok {
		return storage.Project{}, false
	}
	var project storage.Project
	if err := visibleProjects(serverAPI.DB.WithContext(requestContext.Request.Context()), currentUser(requestContext)).First(&project, projectID).Error; err != nil {
		personalNotificationError(requestContext, err)
		return project, false
	}
	return project, true
}

// projectEmail возвращает персональное исключение отдельно от административных webhook-правил.
func (serverAPI *API) projectEmail(requestContext *gin.Context) {
	project, ok := serverAPI.personalProject(requestContext)
	if !ok {
		return
	}
	rule := storage.NotificationSubscription{Mode: "inherit", Events: []string{"build.failed", "build.recovered"}, Environments: []string{"", "staging", "production"}}
	if err := serverAPI.DB.WithContext(requestContext.Request.Context()).Where("user_id = ? AND project_id = ?", currentUser(requestContext).ID, project.ID).Find(&rule).Error; err != nil {
		personalNotificationError(requestContext, err)
		return
	}
	requestContext.Header("Cache-Control", "no-store")
	requestContext.JSON(200, gin.H{"subscription": rule, "can_manage": manages(currentUser(requestContext), project), "project": gin.H{"id": project.ID, "name": project.Name, "has_environments": project.Environments != nil}})
}

// saveProjectEmail заменяет только собственное правило, повторно проверяя видимость внутри транзакции.
func (serverAPI *API) saveProjectEmail(requestContext *gin.Context) {
	projectID, ok := id(requestContext, "id")
	if !ok {
		return
	}
	var input storage.NotificationSubscription
	if requestContext.ShouldBindJSON(&input) != nil || !slices.Contains([]string{"inherit", "custom", "off"}, input.Mode) || !validPersonalFilters(input.Events, input.Environments) {
		fail(requestContext, 400, "invalid personal subscription")
		return
	}
	err := serverAPI.personalTransaction(requestContext, func(transaction *gorm.DB, user storage.User) error {
		var project storage.Project
		if err := visibleProjects(transaction, user).First(&project, projectID).Error; err != nil {
			return err
		}
		var rule storage.NotificationSubscription
		if err := transaction.Where("user_id = ? AND project_id = ?", user.ID, projectID).Find(&rule).Error; err != nil {
			return err
		}
		if rule.Mode == input.Mode && reflect.DeepEqual(rule.Events, input.Events) && reflect.DeepEqual(rule.Environments, input.Environments) {
			return nil
		}
		rule.UserID, rule.ProjectID, rule.Mode, rule.Events, rule.Environments = user.ID, projectID, input.Mode, input.Events, input.Environments
		rule.Revision++
		var err error
		rule.AfterEventID, err = notifications.LatestEvent(transaction)
		if err != nil {
			return err
		}
		return transaction.Save(&rule).Error
	})
	if err != nil {
		personalNotificationError(requestContext, err)
		return
	}
	serverAPI.projectEmail(requestContext)
}

// personalNotificationError исключает адреса из ошибок ограничений БД и технических журналов.
func personalNotificationError(requestContext *gin.Context, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		fail(requestContext, 404, "not found")
		return
	}
	slog.ErrorContext(requestContext.Request.Context(), "personal notification operation failed")
	fail(requestContext, 500, "personal notification operation failed")
}
