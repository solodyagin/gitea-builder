package api

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"gitea-builder/internal/storage"
)

type auditOperation struct{ action, resource string }

var auditOperations = map[string]auditOperation{
	"PUT /api/projects/:id/update-publication":      {"update_publication.update", "project"},
	"POST /api/projects/:id/update-publication/key": {"update_publication.key.replace", "project"},
	"PUT /api/projects/:id/publication":             {"publication.update", "project"},
	"POST /api/projects/:id/publication/token":      {"publication.issue", "project"},
	"DELETE /api/projects/:id/publication/token":    {"publication.revoke", "project"},

	"PUT /api/me/theme":                         {"user.theme", "user"},
	"PUT /api/me/notifications":                 {"notification.personal.update", "user"},
	"POST /api/me/email":                        {"notification.email.request", "user"},
	"PUT /api/projects/:id/email-subscription":  {"notification.subscription.update", "project"},
	"POST /api/email/confirm":                   {"notification.email.confirm", "user"},
	"POST /api/email/unsubscribe":               {"notification.unsubscribe", "user"},
	"POST /api/deploy-servers/test":             {"deploy_server.test", "deploy_server"},
	"POST /api/deploy-servers/:id/test":         {"deploy_server.test", "deploy_server"},
	"DELETE /api/projects/:id/cache":            {"project.cache.clear", "project"},
	"PUT /api/projects/:id/notifications":       {"notification.update", "project"},
	"POST /api/projects/:id/notifications/test": {"notification.test", "project"},
	"POST /api/projects":                        {"project.create", "project"},
	"PATCH /api/projects/:id":                   {"project.update", "project"},
	"DELETE /api/projects/:id":                  {"project.delete", "project"},
	"POST /api/deploy-servers":                  {"deploy_server.create", "deploy_server"},
	"PATCH /api/deploy-servers/:id":             {"deploy_server.update", "deploy_server"},
	"DELETE /api/deploy-servers/:id":            {"deploy_server.delete", "deploy_server"},
	"POST /api/users":                           {"user.create", "user"},
	"DELETE /api/users/:id":                     {"user.delete", "user"},
	"PATCH /api/users/:id":                      {"user.update", "user"},
	"POST /api/me/password":                     {"user.password", "user"},
	"POST /api/builds":                          {"build.trigger", "build"},
	"POST /api/builds/:id/retry":                {"build.retry", "build"},
	"POST /api/builds/:id/cancel":               {"build.cancel", "build"},
	"DELETE /api/queue":                         {"queue.clear", "queue"},
	"POST /api/releases/:id/rollback":           {"release.rollback", "release"},
	"POST /api/releases/:id/promote":            {"release.promote", "release"},
	"PATCH /api/releases/:id":                   {"release.pin", "release"},
	"POST /api/storage/cleanup":                 {"storage.cleanup", "storage"},
}

// auditActions фиксирует успешные и отклонённые действия после JWT, включая panic; тело запроса и ошибки не читаются.
func (serverAPI *API) auditActions() gin.HandlerFunc {
	return func(requestContext *gin.Context) {
		operation, tracked := auditOperations[requestContext.Request.Method+" "+requestContext.FullPath()]
		if !tracked {
			requestContext.Next()
			return
		}
		// Обработчик может изменить пользователя; автор действия фиксируется до его запуска.
		actor := currentUser(requestContext)
		record := storage.AuditEvent{UserID: &actor.ID, Username: actor.Username, ActorType: "user", Action: operation.action, ResourceType: operation.resource}
		if identifier, err := strconv.ParseUint(requestContext.Param("id"), 10, 32); err == nil && identifier > 0 {
			resourceID := uint(identifier)
			record.ResourceID = &resourceID
		}
		if operation.resource == "user" && (operation.action == "user.password" || operation.action == "user.theme" || strings.HasPrefix(operation.action, "notification.personal.") || operation.action == "notification.email.request") {
			record.ResourceID = &actor.ID
		}
		// Записываем сбой до внешнего gin.Recovery и передаём panic дальше, не сохраняя его содержимое.
		defer func() {
			recovered := recover()
			status := requestContext.Writer.Status()
			if recovered != nil {
				requestContext.Set("audit_panic", true)
				if !requestContext.Writer.Written() {
					status = 500
				}
			}
			serverAPI.recordAuditEvent(requestContext, record, status)
			if recovered != nil {
				panic(recovered)
			}
		}()
		requestContext.Next()
	}
}

// auditBuild связывает запрос с принятым заданием, окружением и признаком дедупликации.
func auditBuild(requestContext *gin.Context, build storage.Build, duplicate bool) {
	requestContext.Set("audit_build_id", build.ID)
	requestContext.Set("audit_project_id", build.ProjectID)
	requestContext.Set("audit_environment", build.Environment)
	requestContext.Set("audit_duplicate", duplicate)
}

// recordAuditEvent сохраняет снимок даже после разрыва соединения; ошибка записи не меняет уже выполненную операцию.
func (serverAPI *API) recordAuditEvent(requestContext *gin.Context, record storage.AuditEvent, status int) {
	if resourceID := requestContext.GetUint("audit_resource_id"); resourceID != 0 {
		record.ResourceID = &resourceID
	}
	if projectID := requestContext.GetUint("audit_project_id"); projectID != 0 {
		record.ProjectID = &projectID
	}
	if buildID := requestContext.GetUint("audit_build_id"); buildID != 0 {
		record.BuildID = &buildID
	}
	if record.ResourceType == "project" && record.ProjectID == nil {
		record.ProjectID = record.ResourceID
	}
	if record.ResourceType == "build" {
		if record.ResourceID == nil {
			record.ResourceID = record.BuildID
		}
		if record.BuildID == nil {
			record.BuildID = record.ResourceID
		}
	}
	if environment := requestContext.GetString("audit_environment"); environment == "staging" || environment == "production" {
		record.Environment = environment
	}
	if action := requestContext.GetString("audit_action"); action == "release.unpin" || action == "storage.preview" {
		record.Action = action
	}
	if value, present := requestContext.Get("audit_duplicate"); present {
		duplicate := value.(bool)
		record.Duplicate = &duplicate
	}
	if value, present := requestContext.Get("audit_count"); present {
		count := value.(int)
		record.AffectedCount = &count
	}
	record.StatusCode = status
	record.Outcome = "failure"
	if status >= 200 && status < 300 && !requestContext.GetBool("audit_panic") {
		record.Outcome = "success"
	}
	record.IP = requestContext.ClientIP()
	record.RequestID = requestContext.Writer.Header().Get("X-Request-ID")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(requestContext.Request.Context()), 2*time.Second)
	defer cancel()
	if err := serverAPI.DB.WithContext(ctx).Create(&record).Error; err != nil {
		slog.ErrorContext(ctx, "action audit persistence failed", "action", record.Action, "request_id", record.RequestID)
	}
}

// auditEvents возвращает администраторам журнал с точными фильтрами и курсором; запросы и значения секретов не доступны.
func (serverAPI *API) auditEvents(requestContext *gin.Context) {
	query := serverAPI.DB.WithContext(requestContext.Request.Context()).Model(&storage.AuditEvent{})
	search := strings.TrimSpace(requestContext.Query("q"))
	if len(search) > 256 {
		fail(requestContext, 400, "search is too long")
		return
	}
	if search != "" {
		pattern := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(search)) + "%"
		query = query.Where("LOWER(username) LIKE ? ESCAPE '!' OR LOWER(ip) LIKE ? ESCAPE '!' OR LOWER(request_id) LIKE ? ESCAPE '!'", pattern, pattern, pattern)
	}
	for _, field := range []string{"action", "resource_type", "environment", "outcome", "actor_type"} {
		value := requestContext.Query(field)
		if value == "" {
			continue
		}
		valid := false
		switch field {
		case "action":
			valid = value == "user.zitadel.create" || value == "user.zitadel.sync" || value == "release.unpin" || value == "storage.preview" || value == "build.webhook"
			for _, operation := range auditOperations {
				valid = valid || operation.action == value
			}
		case "resource_type":
			valid = value == "project" || value == "build" || value == "release" || value == "deploy_server" || value == "user" || value == "queue" || value == "storage"
		case "environment":
			valid = value == "staging" || value == "production"
		case "outcome":
			valid = value == "success" || value == "failure"
		case "actor_type":
			valid = value == "user" || value == "webhook"
		}
		if !valid {
			fail(requestContext, 400, "invalid "+field)
			return
		}
		query = query.Where(field+" = ?", value)
	}
	for _, field := range []string{"user_id", "project_id", "resource_id", "build_id", "cursor"} {
		if value := requestContext.Query(field); value != "" {
			identifier, err := strconv.ParseInt(value, 10, 64)
			if err != nil || identifier <= 0 {
				fail(requestContext, 400, "invalid "+field)
				return
			}
			if field == "cursor" {
				query = query.Where("id < ?", identifier)
			} else {
				query = query.Where(field+" = ?", identifier)
			}
		}
	}
	var from, to time.Time
	for _, filter := range []struct {
		name, comparison string
		target           *time.Time
	}{{"from", ">=", &from}, {"to", "<=", &to}} {
		if value := requestContext.Query(filter.name); value != "" {
			parsed, err := time.Parse(time.RFC3339, value)
			if err != nil {
				fail(requestContext, 400, "invalid "+filter.name)
				return
			}
			*filter.target = parsed
			query = query.Where("created_at "+filter.comparison+" ?", parsed.UTC())
		}
	}
	if !from.IsZero() && !to.IsZero() && from.After(to) {
		fail(requestContext, 400, "invalid date range")
		return
	}
	limit := parseLimit(requestContext, 50, 100)
	records := make([]storage.AuditEvent, 0)
	if err := query.Order("id DESC").Limit(limit + 1).Find(&records).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	next := ""
	if len(records) > limit {
		records = records[:limit]
		next = strconv.FormatUint(uint64(records[len(records)-1].ID), 10)
	}
	requestContext.Header("Cache-Control", "no-store")
	requestContext.JSON(200, gin.H{"items": records, "next_cursor": next})
}

// publicEmailAudit записывает публичное действие без токена, адреса и личности владельца ссылки.
func (serverAPI *API) publicEmailAudit() gin.HandlerFunc {
	return func(requestContext *gin.Context) {
		requestContext.Next()
		operation := auditOperations[requestContext.Request.Method+" "+requestContext.FullPath()]
		serverAPI.recordAuditEvent(requestContext, storage.AuditEvent{ActorType: "user", Action: operation.action, ResourceType: operation.resource}, requestContext.Writer.Status())
	}
}
