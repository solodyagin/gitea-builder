package notifications

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

var Events = []string{"build.failed", "build.recovered", "build.succeeded", "release.promoted", "release.rolled_back"}

type Payload struct {
	Version     int       `json:"version"`
	DeliveryID  string    `json:"delivery_id"`
	Event       string    `json:"event"`
	Events      []string  `json:"events"`
	ProjectID   uint      `json:"project_id"`
	BuildID     *uint     `json:"build_id"`
	Environment string    `json:"environment"`
	CommitSHA   string    `json:"commit_sha,omitempty"`
	Status      string    `json:"status"`
	OccurredAt  time.Time `json:"occurred_at"`
	BuildURL    string    `json:"build_url,omitempty"`
}

// Matches проверяет подписку на хотя бы одно событие, чтобы recovery и production не создавали дубликаты одной доставки.
func Matches(subscriptions, events []string) bool {
	for _, event := range events {
		if slices.Contains(subscriptions, event) {
			return true
		}
	}
	return false
}

// EndpointHash привязывает отложенную доставку к адресу канала, не сохраняя адреса получателей или ключ подписи.
func EndpointHash(channel config.NotificationChannel) string {
	endpoint := channel.URL

	hash := sha256.Sum256([]byte(endpoint))
	return hex.EncodeToString(hash[:])
}

// NewDelivery формирует неизменяемый безопасный payload и случайный ID; ключ подписи не сохраняется в БД.
func NewDelivery(payload Payload, channel config.NotificationChannel) (storage.NotificationDelivery, error) {
	identifier := make([]byte, 16)
	if _, err := rand.Read(identifier); err != nil {
		return storage.NotificationDelivery{}, err
	}
	payload.Version, payload.DeliveryID = 1, hex.EncodeToString(identifier)
	payload.OccurredAt = payload.OccurredAt.UTC()
	encoded, err := json.Marshal(payload)
	if err != nil {
		return storage.NotificationDelivery{}, err
	}
	now := time.Now().UTC()
	return storage.NotificationDelivery{ID: payload.DeliveryID, ProjectID: payload.ProjectID, BuildID: payload.BuildID, Channel: channel.Name, Environment: payload.Environment, Event: payload.Event, Payload: string(encoded), EndpointHash: EndpointHash(channel), Status: "pending", CreatedAt: now, NextAttemptAt: now}, nil
}

// discover атомарно сохраняет outbox и курсор журнала очереди; сетевых запросов внутри транзакции нет.
func (worker *Worker) discover(ctx context.Context) error {
	return worker.db.WithContext(ctx).Transaction(func(transaction *gorm.DB) error {
		var cursor storage.NotificationCursor
		if err := transaction.Clauses(clause.Locking{Strength: "UPDATE"}).First(&cursor, 1).Error; err != nil {
			return err
		}
		var events []storage.BuildEvent
		if err := transaction.Select("id", "build_id", "event_type", "created_at").Where("id > ?", cursor.LastEventID).Order("id").Limit(100).Find(&events).Error; err != nil {
			return err
		}
		for _, event := range events {
			if event.EventType == "success" || event.EventType == "failed" {
				if err := worker.capture(transaction, event); err != nil {
					return err
				}
			}
			cursor.LastEventID = event.ID
		}
		return transaction.Save(&cursor).Error
	})
}

// capture классифицирует результат по журналу, сохраняя recovery отдельно для каждого проекта и окружения.
func (worker *Worker) capture(transaction *gorm.DB, event storage.BuildEvent) error {
	var build storage.Build
	if err := transaction.Preload("Project").First(&build, event.BuildID).Error; err != nil {
		return err
	}
	payload := Payload{ProjectID: build.ProjectID, BuildID: &build.ID, Environment: build.Environment, Status: event.EventType, OccurredAt: event.CreatedAt, BuildURL: fmt.Sprintf("%s/builds/%d", strings.TrimRight(worker.settings.BuilderURL, "/"), build.ID)}
	// SHA берётся только при строгой форме: произвольный текст ручного запроса не попадает в уведомления.
	if validCommit.MatchString(build.CommitSHA) {
		payload.CommitSHA = build.CommitSHA
	}
	payload.Event, payload.Events = "build.failed", []string{"build.failed"}
	if event.EventType == "success" {
		payload.Event, payload.Events = "build.succeeded", []string{"build.succeeded"}
		var previous storage.BuildEvent
		if err := transaction.Model(&storage.BuildEvent{}).Select("build_events.event_type").Joins("JOIN builds ON builds.id = build_events.build_id").Where("build_events.id < ? AND builds.project_id = ? AND builds.environment = ? AND build_events.event_type IN ?", event.ID, build.ProjectID, build.Environment, []string{"success", "failed"}).Order("build_events.id DESC").Limit(1).Find(&previous).Error; err != nil {
			return err
		}
		if previous.EventType == "failed" {
			payload.Event = "build.recovered"
			payload.Events = append(payload.Events, "build.recovered")
		}
		if build.Environment == "production" {
			if build.Promotion {
				payload.Event = "release.promoted"
			} else if build.SourceReleaseID != nil {
				payload.Event = "release.rolled_back"
			}
			if payload.Event == "release.promoted" || payload.Event == "release.rolled_back" {
				payload.Events = append(payload.Events, payload.Event)
			}
		}
	}
	var rules []storage.NotificationRule
	if err := transaction.Where("project_id = ? AND environment = ? AND enabled = ? AND after_event_id < ?", build.ProjectID, build.Environment, true, event.ID).Find(&rules).Error; err != nil {
		return err
	}
	for _, rule := range rules {
		if !Matches(rule.Events, payload.Events) {
			continue
		}
		channel, available := worker.settings.Channel(rule.Channel, build.Project.OwnerID != nil)
		if !available {
			continue
		}
		channel.Name = rule.Channel
		delivery, err := NewDelivery(payload, channel)
		if err != nil {
			return err
		}
		delivery.RuleID, delivery.BuildEventID = &rule.ID, &event.ID
		if err := transaction.Clauses(clause.OnConflict{DoNothing: true}).Omit("Attempts").Create(&delivery).Error; err != nil {
			return err
		}
	}
	return worker.capturePersonal(transaction, event, payload, build.Project)
}

// capturePersonal создаёт одну доставку пользователю на результат независимо от числа совпавших событий.
func (worker *Worker) capturePersonal(tx *gorm.DB, event storage.BuildEvent, payload Payload, project storage.Project) error {
	if !worker.settings.EmailEnabled() {
		return nil
	}
	var profiles []storage.NotificationProfile
	if err := tx.Where("enabled = ? AND email <> ''", true).Find(&profiles).Error; err != nil {
		return err
	}
	for _, profile := range profiles {
		var user storage.User
		var rule storage.NotificationSubscription
		if err := tx.First(&user, profile.UserID).Error; err != nil {
			if err == gorm.ErrRecordNotFound {
				continue
			}
			return err
		}
		if !Visible(user, project) {
			continue
		}
		if err := tx.Where("user_id = ? AND project_id = ?", user.ID, project.ID).Find(&rule).Error; err != nil {
			return err
		}
		if !Effective(profile, rule, event.ID, payload) {
			continue
		}
		delivery, err := NewDelivery(payload, config.NotificationChannel{Name: "personal-email"})
		if err != nil {
			return err
		}
		delivery.Kind, delivery.RecipientID, delivery.EmailVersion, delivery.PreferenceHash = "personal_email", user.ID, profile.EmailVersion, PreferenceHash(profile, rule)
		delivery.BuildEventID = &event.ID
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Omit("Attempts").Create(&delivery).Error; err != nil {
			return err
		}
	}
	return nil
}
