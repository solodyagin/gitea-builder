package storage

import (
	"time"

	"gorm.io/gorm"
)

// AuditEvent хранит безопасный снимок действия API без тел запросов, значений настроек и внешних ключей.
type AuditEvent struct {
	ID            uint      `json:"id" gorm:"primaryKey"`
	UserID        *uint     `json:"user_id"`
	Username      string    `json:"username"`
	ActorType     string    `json:"actor_type"`
	Action        string    `json:"action"`
	ResourceType  string    `json:"resource_type"`
	ResourceID    *uint     `json:"resource_id"`
	ProjectID     *uint     `json:"project_id"`
	BuildID       *uint     `json:"build_id"`
	Environment   string    `json:"environment"`
	Fields        []string  `json:"fields" gorm:"serializer:json"`
	AffectedCount *int      `json:"affected_count"`
	Duplicate     *bool     `json:"duplicate"`
	Outcome       string    `json:"outcome"`
	StatusCode    int       `json:"status_code"`
	IP            string    `json:"ip"`
	RequestID     string    `json:"request_id"`
	CreatedAt     time.Time `json:"created_at"`
}

// BeforeCreate нормализует время в UTC для одинаковой фильтрации SQLite/PostgreSQL и сохраняет пустые имена полей как массив.
func (event *AuditEvent) BeforeCreate(_ *gorm.DB) error {
	if event.CreatedAt.IsZero() {
		event.CreatedAt = time.Now().UTC()
	} else {
		event.CreatedAt = event.CreatedAt.UTC()
	}
	if event.Fields == nil {
		event.Fields = []string{}
	}
	return nil
}
