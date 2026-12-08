package storage

import "time"

type NotificationRule struct {
	ID           uint     `json:"id" gorm:"primaryKey"`
	ProjectID    uint     `json:"project_id"`
	Environment  string   `json:"environment"`
	Channel      string   `json:"channel"`
	Enabled      bool     `json:"enabled"`
	Events       []string `json:"events" gorm:"serializer:json"`
	AfterEventID uint     `json:"-"`
}

type NotificationCursor struct {
	ID          uint `gorm:"primaryKey;autoIncrement:false"`
	LastEventID uint
}

type NotificationDelivery struct {
	Kind           string                `json:"-"`
	RecipientID    uint                  `json:"-"`
	EmailVersion   uint                  `json:"-"`
	PreferenceHash string                `json:"-"`
	ID             string                `json:"id" gorm:"primaryKey"`
	ProjectID      uint                  `json:"project_id"`
	RuleID         *uint                 `json:"-"`
	BuildEventID   *uint                 `json:"-"`
	BuildID        *uint                 `json:"build_id"`
	Environment    string                `json:"environment"`
	Channel        string                `json:"channel"`
	Event          string                `json:"event"`
	Status         string                `json:"status"`
	AttemptCount   int                   `json:"attempt_count"`
	NextAttemptAt  time.Time             `json:"next_attempt_at"`
	CreatedAt      time.Time             `json:"created_at"`
	FinishedAt     *time.Time            `json:"finished_at"`
	ErrorKind      string                `json:"error_kind"`
	EndpointHash   string                `json:"-"`
	Payload        string                `json:"-"`
	Attempts       []NotificationAttempt `json:"attempts" gorm:"foreignKey:DeliveryID"`
}

type NotificationAttempt struct {
	ID         uint      `json:"id" gorm:"primaryKey"`
	DeliveryID string    `json:"delivery_id"`
	Number     int       `json:"number"`
	StatusCode int       `json:"status_code"`
	ErrorKind  string    `json:"error_kind"`
	DurationMS int64     `json:"duration_ms"`
	CreatedAt  time.Time `json:"created_at"`
}

// NotificationProfile хранит подтверждённый адрес и личные настройки; секреты не сериализуются в API.
type NotificationProfile struct {
	UserID                uint       `json:"-" gorm:"primaryKey;autoIncrement:false"`
	Email                 string     `json:"email"`
	PendingEmail          string     `json:"pending_email"`
	VerificationHash      string     `json:"-"`
	VerificationExpiresAt *time.Time `json:"-"`
	VerificationSentAt    *time.Time `json:"-"`
	VerificationWindow    *time.Time `json:"-"`
	VerificationCount     int        `json:"-"`
	EmailVersion          uint       `json:"-"`
	Revision              uint       `json:"-"`
	Enabled               bool       `json:"enabled"`
	Subscribed            bool       `json:"subscribed"`
	Events                []string   `json:"events" gorm:"serializer:json"`
	Environments          []string   `json:"environments" gorm:"serializer:json"`
	AfterEventID          uint       `json:"-"`
}

// NotificationSubscription заменяет общую подписку для одного проекта, сохраняя исключения при общем отключении.
type NotificationSubscription struct {
	UserID       uint     `json:"-" gorm:"primaryKey;autoIncrement:false"`
	ProjectID    uint     `json:"-" gorm:"primaryKey;autoIncrement:false"`
	Mode         string   `json:"mode"`
	Events       []string `json:"events" gorm:"serializer:json"`
	Environments []string `json:"environments" gorm:"serializer:json"`
	Revision     uint     `json:"-"`
	AfterEventID uint     `json:"-"`
}
