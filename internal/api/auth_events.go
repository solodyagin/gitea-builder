package api

import (
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"gitea-builder/internal/storage"
)

// authRateLimit записывает отклонённую ограничителем попытку без чтения тела с секретами.
func (serverAPI *API) authRateLimit(maxRequests int, method string) gin.HandlerFunc {
	limiter := rateLimit(maxRequests)
	return func(requestContext *gin.Context) {
		limiter(requestContext)
		if requestContext.IsAborted() && requestContext.Writer.Status() == 429 {
			serverAPI.logAuthEvent(requestContext, "auth.login", "failure", method, storage.User{})
		}
	}
}

// authEvents возвращает администраторам журнал от новых записей к старым с поиском и курсором.
func (serverAPI *API) authEvents(requestContext *gin.Context) {
	query := serverAPI.DB.WithContext(requestContext.Request.Context()).Model(&storage.AuthEvent{})
	search := strings.TrimSpace(requestContext.Query("q"))
	if len(search) > 256 {
		fail(requestContext, 400, "search is too long")
		return
	}
	if search != "" {
		pattern := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(search)) + "%"
		query = query.Where("LOWER(username) LIKE ? ESCAPE '!' OR LOWER(ip) LIKE ? ESCAPE '!' OR LOWER(request_id) LIKE ? ESCAPE '!'", pattern, pattern, pattern)
	}
	for _, filter := range []struct {
		key     string
		allowed []string
	}{
		{"event", []string{"auth.login", "auth.logout"}},
		{"outcome", []string{"success", "failure"}},
	} {
		value := requestContext.Query(filter.key)
		if value == "" {
			continue
		}
		if value != filter.allowed[0] && value != filter.allowed[1] {
			fail(requestContext, 400, "invalid "+filter.key)
			return
		}
		query = query.Where(filter.key+" = ?", value)
	}
	var from, to time.Time
	for _, filter := range []struct {
		key, comparison string
		target          *time.Time
	}{{"from", ">=", &from}, {"to", "<=", &to}} {
		if value := requestContext.Query(filter.key); value != "" {
			parsed, err := time.Parse(time.RFC3339, value)
			if err != nil {
				fail(requestContext, 400, "invalid "+filter.key)
				return
			}
			*filter.target = parsed
			query = query.Where("created_at "+filter.comparison+" ?", parsed)
		}
	}
	if !from.IsZero() && !to.IsZero() && from.After(to) {
		fail(requestContext, 400, "invalid date range")
		return
	}
	if value := requestContext.Query("cursor"); value != "" {
		cursor, err := strconv.ParseUint(value, 10, 64)
		if err != nil || cursor == 0 {
			fail(requestContext, 400, "invalid cursor")
			return
		}
		query = query.Where("id < ?", cursor)
	}
	limit := parseLimit(requestContext, 50, 100)
	records := make([]storage.AuthEvent, 0)
	if err := query.Order("id DESC").Limit(limit + 1).Find(&records).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	nextCursor := ""
	if len(records) > limit {
		records = records[:limit]
		nextCursor = strconv.FormatUint(uint64(records[len(records)-1].ID), 10)
	}
	requestContext.Header("Cache-Control", "no-store")
	requestContext.JSON(200, gin.H{"items": records, "next_cursor": nextCursor})
}
