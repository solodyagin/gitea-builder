package notifications

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

var validCommit = regexp.MustCompile(`^[a-fA-F0-9]{40}([a-fA-F0-9]{24})?$`)

type Worker struct {
	tokenKey      []byte
	db            *gorm.DB
	settings      config.Notifications
	client        *http.Client
	smtpTLSConfig *tls.Config
}

// New создаёт последовательный отправитель с собственным transport, тайм-аутом и запретом перенаправления подписанного запроса.
func New(db *gorm.DB, settings config.Notifications, keys ...[]byte) *Worker {
	var key []byte
	if len(keys) > 0 {
		key = keys[0]
	}
	return &Worker{tokenKey: key, db: db, settings: settings, smtpTLSConfig: &tls.Config{MinVersion: tls.VersionTLS12}, client: &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone(), Timeout: 5 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Run собирает завершения из журнала и доставляет outbox; остановка отменяет сетевые операции до закрытия БД.
func (worker *Worker) Run(ctx context.Context) {
	if !worker.settings.Enabled {
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	defer worker.client.CloseIdleConnections()
	for {
		if err := worker.discover(ctx); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "notification event capture failed")
		}
		if err := worker.deliver(ctx); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "notification outbox processing failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Signature подписывает timestamp и точные байты тела; получатель проверяет подпись, свежесть времени и delivery ID.
func Signature(secret, timestamp, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp + "." + body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// deliver обрабатывает готовые попытки без блокировок очереди; смена адреса или отключение правила отменяют ожидающую доставку.
func (worker *Worker) deliver(ctx context.Context) error {
	var deliveries []storage.NotificationDelivery
	if err := worker.db.WithContext(ctx).Where("status = ? AND next_attempt_at <= ?", "pending", time.Now().UTC()).Order("next_attempt_at, id").Limit(20).Find(&deliveries).Error; err != nil {
		return err
	}
	for _, delivery := range deliveries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		channel, reason, err := worker.channelFor(ctx, delivery)
		if err != nil {
			return err
		}
		if reason != "" {
			if err := worker.db.WithContext(ctx).Model(&delivery).Updates(map[string]any{"status": "cancelled", "error_kind": reason, "finished_at": time.Now().UTC()}).Error; err != nil {
				return err
			}
			continue
		}
		started := time.Now()
		code, errorKind := worker.send(ctx, channel, delivery)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		now := time.Now().UTC()
		attempt := storage.NotificationAttempt{DeliveryID: delivery.ID, Number: delivery.AttemptCount + 1, StatusCode: code, ErrorKind: errorKind, DurationMS: time.Since(started).Milliseconds(), CreatedAt: now}
		delivery.AttemptCount, delivery.ErrorKind = attempt.Number, errorKind
		delivery.NextAttemptAt = now.Add(min(5*time.Second*time.Duration(1<<(attempt.Number-1)), 5*time.Minute))
		if errorKind == "" {
			delivery.Status, delivery.FinishedAt = "delivered", &now
		} else if attempt.Number >= 8 {
			delivery.Status, delivery.FinishedAt = "failed", &now
		}
		if err := worker.db.WithContext(ctx).Transaction(func(transaction *gorm.DB) error {
			if err := transaction.Create(&attempt).Error; err != nil {
				return err
			}
			return transaction.Omit("Attempts").Save(&delivery).Error
		}); err != nil {
			return err
		}
		if errorKind != "" {
			slog.WarnContext(ctx, "notification delivery failed", "delivery_id", delivery.ID, "status_code", code, "attempt", attempt.Number)
		}
	}
	return nil
}

// channelFor повторно проверяет актуальное правило и владельца проекта; удалённый канал или новый адрес не получают старый payload.
func (worker *Worker) channelFor(ctx context.Context, delivery storage.NotificationDelivery) (config.NotificationChannel, string, error) {
	if delivery.Kind == "personal_email" {
		return config.NotificationChannel{}, worker.personalReason(ctx, delivery), nil
	}
	var project storage.Project
	if err := worker.db.WithContext(ctx).First(&project, delivery.ProjectID).Error; err != nil {
		return config.NotificationChannel{}, "", err
	}
	channel, available := worker.settings.Channel(delivery.Channel, project.OwnerID != nil)
	if !available || EndpointHash(channel) != delivery.EndpointHash {
		return channel, "channel_unavailable", nil
	}
	if delivery.RuleID != nil {
		var rule storage.NotificationRule
		if err := worker.db.WithContext(ctx).Where("id = ? AND project_id = ?", *delivery.RuleID, delivery.ProjectID).Limit(1).Find(&rule).Error; err != nil {
			return channel, "", err
		}
		var payload Payload
		if err := json.Unmarshal([]byte(delivery.Payload), &payload); err != nil {
			return channel, "invalid_payload", nil
		}
		if !rule.Enabled || rule.Channel != delivery.Channel || rule.Environment != delivery.Environment || !Matches(rule.Events, payload.Events) {
			return channel, "rule_disabled", nil
		}
	}
	return channel, "", nil
}

// send отправляет сохранённый безопасный payload через выбранный транспорт; тело ответа и транспортная ошибка не сохраняются и не выводятся.
func (worker *Worker) send(ctx context.Context, channel config.NotificationChannel, delivery storage.NotificationDelivery) (int, string) {
	if delivery.Kind == "personal_email" {
		return worker.sendPersonal(ctx, delivery)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, channel.URL, strings.NewReader(delivery.Payload))
	if err != nil {
		return 0, "configuration_error"
	}
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-GB-Timestamp", timestamp)
	request.Header.Set("X-GB-Signature", Signature(channel.Secret, timestamp, delivery.Payload))
	request.Header.Set("X-GB-Delivery", delivery.ID)
	request.Header.Set("X-GB-Event", delivery.Event)
	response, err := worker.client.Do(request)
	if err != nil {
		return 0, "network_error"
	}
	defer response.Body.Close()
	if _, err := io.Copy(io.Discard, io.LimitReader(response.Body, 8192)); err != nil {
		return response.StatusCode, "network_error"
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return response.StatusCode, "http_error"
	}
	return response.StatusCode, ""
}

// personalReason отменяет ожидающее письмо при смене адреса, правил или потере доступа, не раскрывая причину наружу.
func (worker *Worker) personalReason(ctx context.Context, delivery storage.NotificationDelivery) string {
	if !worker.settings.EmailEnabled() {
		return "subscription_unavailable"
	}
	db := worker.db.WithContext(ctx)
	var profile storage.NotificationProfile
	var user storage.User
	var project storage.Project
	var rule storage.NotificationSubscription
	if db.First(&profile, "user_id = ?", delivery.RecipientID).Error != nil || db.First(&user, delivery.RecipientID).Error != nil || db.First(&project, delivery.ProjectID).Error != nil {
		return "subscription_unavailable"
	}
	if db.Where("user_id = ? AND project_id = ?", user.ID, project.ID).Find(&rule).Error != nil {
		return "subscription_unavailable"
	}
	var payload Payload
	if json.Unmarshal([]byte(delivery.Payload), &payload) != nil {
		return "invalid_payload"
	}
	if delivery.BuildEventID == nil || !Visible(user, project) || profile.EmailVersion != delivery.EmailVersion || PreferenceHash(profile, rule) != delivery.PreferenceHash || !Effective(profile, rule, *delivery.BuildEventID, payload) {
		return "subscription_unavailable"
	}
	return ""
}
