package api

import (
	"regexp"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gitea-builder/internal/notifications"
	"gitea-builder/internal/storage"
)

var (
	notificationCursorPattern  = regexp.MustCompile(`^[a-f0-9]{32}$`)
	notificationChannelPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
)

// notificationProject ограничивает правила, историю и тесты администратором или владельцем проекта.
func (serverAPI *API) notificationProject(requestContext *gin.Context) (storage.Project, bool) {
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

// notificationRules возвращает настройки и только имена доступных каналов, исключая URL и ключи подписи.
func (serverAPI *API) notificationRules(requestContext *gin.Context) {
	project, ok := serverAPI.notificationProject(requestContext)
	if !ok {
		return
	}
	var rules []storage.NotificationRule
	if err := serverAPI.DB.WithContext(requestContext.Request.Context()).Where("project_id = ?", project.ID).Order("id").Find(&rules).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	channels := []string{}
	for _, channel := range serverAPI.Config.Notifications.Channels {
		if _, allowed := serverAPI.Config.Notifications.Channel(channel.Name, project.OwnerID != nil); allowed {
			channels = append(channels, channel.Name)
		}
	}
	requestContext.JSON(200, gin.H{"enabled": serverAPI.Config.Notifications.Enabled, "channels": channels, "rules": rules, "project": gin.H{"id": project.ID, "name": project.Name, "has_environments": project.Environments != nil}})
}

// saveNotificationRules атомарно заменяет подписки проекта; новые правила действуют только на будущие события очереди.
func (serverAPI *API) saveNotificationRules(requestContext *gin.Context) {
	serverAPI.serversMu.Lock()
	defer serverAPI.serversMu.Unlock()
	project, ok := serverAPI.notificationProject(requestContext)
	if !ok {
		return
	}
	var input struct {
		Rules []struct {
			Environment string   `json:"environment"`
			Channel     string   `json:"channel"`
			Enabled     bool     `json:"enabled"`
			Events      []string `json:"events"`
		} `json:"rules"`
	}
	if requestContext.ShouldBindJSON(&input) != nil || input.Rules == nil || len(input.Rules) > 20 {
		fail(requestContext, 400, "expected up to 20 notification rules")
		return
	}
	seen := map[string]bool{}
	for _, rule := range input.Rules {
		if (project.Environments == nil && rule.Environment != "") || (project.Environments != nil && rule.Environment != "staging" && rule.Environment != "production") {
			fail(requestContext, 400, "invalid notification environment")
			return
		}
		key := rule.Environment + "/" + rule.Channel
		if !notificationChannelPattern.MatchString(rule.Channel) || seen[key] || len(rule.Events) == 0 || len(rule.Events) > len(notifications.Events) {
			fail(requestContext, 400, "invalid or duplicate notification rule")
			return
		}
		seen[key] = true
		for _, event := range rule.Events {
			if !slices.Contains(notifications.Events, event) {
				fail(requestContext, 400, "invalid notification event")
				return
			}
		}
		if rule.Enabled {
			if _, allowed := serverAPI.Config.Notifications.Channel(rule.Channel, project.OwnerID != nil); !allowed {
				fail(requestContext, 400, "notification channel unavailable for project")
				return
			}
		}
	}
	err := serverAPI.DB.WithContext(requestContext.Request.Context()).Transaction(func(transaction *gorm.DB) error {
		var latest uint
		if err := transaction.Model(&storage.BuildEvent{}).Select("COALESCE(MAX(id),0)").Scan(&latest).Error; err != nil {
			return err
		}
		var existing []storage.NotificationRule
		if err := transaction.Where("project_id = ?", project.ID).Find(&existing).Error; err != nil {
			return err
		}
		keep := []uint{}
		for _, inputRule := range input.Rules {
			rule := storage.NotificationRule{ProjectID: project.ID, Environment: inputRule.Environment, Channel: inputRule.Channel, Enabled: inputRule.Enabled, Events: inputRule.Events, AfterEventID: latest}
			slices.Sort(rule.Events)
			rule.Events = slices.Compact(rule.Events)
			for _, old := range existing {
				if old.Environment == rule.Environment && old.Channel == rule.Channel {
					rule.ID = old.ID
					// Не теряем события между сохранениями неизменившейся подписки.
					if old.Enabled && rule.Enabled && slices.Equal(old.Events, rule.Events) {
						rule.AfterEventID = old.AfterEventID
					}
				}
			}
			if err := transaction.Save(&rule).Error; err != nil {
				return err
			}
			keep = append(keep, rule.ID)
		}
		deletions := transaction.Where("project_id = ?", project.ID)
		if len(keep) > 0 {
			deletions = deletions.Where("id NOT IN ?", keep)
		}
		return deletions.Delete(&storage.NotificationRule{}).Error
	})
	if err != nil {
		dbError(requestContext, err)
		return
	}
	requestContext.Status(204)
}

// testNotification ставит тест в outbox, не выполняя сетевую отправку в API; лимит маршрута ограничивает повторные отправки.
func (serverAPI *API) testNotification(requestContext *gin.Context) {
	serverAPI.serversMu.Lock()
	defer serverAPI.serversMu.Unlock()
	project, ok := serverAPI.notificationProject(requestContext)
	if !ok {
		return
	}
	var input struct {
		Channel     string `json:"channel"`
		Environment string `json:"environment"`
	}
	if requestContext.ShouldBindJSON(&input) != nil {
		fail(requestContext, 400, "invalid notification test")
		return
	}
	if (project.Environments == nil && input.Environment != "") || (project.Environments != nil && input.Environment != "staging" && input.Environment != "production") {
		fail(requestContext, 400, "invalid notification environment")
		return
	}
	channel, allowed := serverAPI.Config.Notifications.Channel(input.Channel, project.OwnerID != nil)
	if !allowed {
		fail(requestContext, 400, "notification channel unavailable for project")
		return
	}
	requestContext.Set("audit_environment", input.Environment)
	delivery, err := notifications.NewDelivery(notifications.Payload{Event: "notification.test", Events: []string{"notification.test"}, ProjectID: project.ID, Environment: input.Environment, Status: "test", OccurredAt: time.Now().UTC()}, channel)
	if err == nil {
		err = serverAPI.DB.WithContext(requestContext.Request.Context()).Omit("Attempts").Create(&delivery).Error
	}
	if err != nil {
		dbError(requestContext, err)
		return
	}
	requestContext.JSON(202, gin.H{"delivery_id": delivery.ID})
}

// notificationDeliveries возвращает владельцу историю и безопасные результаты попыток, без адресов, подписей и payload.
func (serverAPI *API) notificationDeliveries(requestContext *gin.Context) {
	project, ok := serverAPI.notificationProject(requestContext)
	if !ok {
		return
	}
	query := serverAPI.DB.WithContext(requestContext.Request.Context()).Where("project_id = ? AND kind <> ?", project.ID, "personal_email")
	if cursor := requestContext.Query("cursor"); cursor != "" {
		if !notificationCursorPattern.MatchString(cursor) {
			fail(requestContext, 400, "invalid cursor")
			return
		}
		var anchor storage.NotificationDelivery
		if err := serverAPI.DB.WithContext(requestContext.Request.Context()).Select("id", "created_at").Where("project_id = ? AND id = ? AND kind <> ?", project.ID, cursor, "personal_email").First(&anchor).Error; err != nil {
			dbError(requestContext, err)
			return
		}
		query = query.Where("created_at < ? OR (created_at = ? AND id < ?)", anchor.CreatedAt, anchor.CreatedAt, anchor.ID)
	}
	var deliveries []storage.NotificationDelivery
	if err := query.Preload("Attempts", func(transaction *gorm.DB) *gorm.DB { return transaction.Order("number") }).Order("created_at DESC, id DESC").Limit(51).Find(&deliveries).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	next := ""
	if len(deliveries) > 50 {
		deliveries = deliveries[:50]
		next = deliveries[49].ID
	}
	requestContext.JSON(200, gin.H{"items": deliveries, "next_cursor": next})
}
