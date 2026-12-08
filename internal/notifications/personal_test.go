package notifications

import (
	"context"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

// addPersonal создаёт явно включённую подтверждённую подписку для тестов доставки.
func addPersonal(t *testing.T, worker *Worker, email string) storage.NotificationProfile {
	t.Helper()
	user := storage.User{Username: email, Role: "viewer"}
	if err := worker.db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	profile := DefaultProfile(user.ID)
	profile.Enabled = true
	profile.Subscribed = true
	profile.Email = email
	if err := worker.db.Create(&profile).Error; err != nil {
		t.Fatal(err)
	}
	worker.tokenKey = []byte(strings.Repeat("k", 32))
	worker.settings.SMTP.Address = "127.0.0.1:1"
	return profile
}

func TestPersonalEffectivePrecedence(t *testing.T) {
	profile := DefaultProfile(1)
	profile.Enabled = true
	profile.Subscribed = true
	profile.Email = "one@example.com"
	payload := Payload{Environment: "production", Events: []string{"build.failed"}}
	if !Effective(profile, storage.NotificationSubscription{}, 1, payload) {
		t.Fatal("global subscription missing")
	}
	rule := storage.NotificationSubscription{UserID: 1, Mode: "custom", Events: []string{"build.succeeded"}, Environments: []string{"production"}}
	if Effective(profile, rule, 1, payload) {
		t.Fatal("custom merged with global")
	}
	payload.Events = []string{"build.succeeded"}
	if !Effective(profile, rule, 1, payload) {
		t.Fatal("custom ignored")
	}
	profile.Subscribed = false
	if !Effective(profile, rule, 1, payload) {
		t.Fatal("global opt-out overrode custom")
	}
	rule.Mode = "off"
	if Effective(profile, rule, 1, payload) {
		t.Fatal("project off ignored")
	}
	rule.Mode = "custom"
	profile.Enabled = false
	if Effective(profile, rule, 1, payload) {
		t.Fatal("master off ignored")
	}
	profile.Enabled = true
	rule.AfterEventID = 1
	if Effective(profile, rule, 1, payload) {
		t.Fatal("old events replayed")
	}
	profile.Email = ""
	if Effective(profile, rule, 2, payload) {
		t.Fatal("unverified address used")
	}
}

func TestPersonalCaptureDeduplicatesAndRechecksAccess(t *testing.T) {
	worker, project := setupWorker(t, nil)
	profile := addPersonal(t, worker, "personal@example.com")
	addEvent(t, worker.db, project, "failed", "", false, false)
	addEvent(t, worker.db, project, "success", "", false, false)
	profile.Events = []string{"build.recovered", "build.succeeded"}
	worker.db.Save(&profile)
	discover(t, worker)
	var deliveries []storage.NotificationDelivery
	worker.db.Find(&deliveries)
	if len(deliveries) != 1 || deliveries[0].RecipientID != profile.UserID {
		t.Fatal("duplicate personal result", len(deliveries))
	}
	if reason := worker.personalReason(context.Background(), deliveries[0]); reason != "" {
		t.Fatal(reason)
	}
	// Новый владелец личного проекта закрывает доступ прежнему подписчику.
	owner := storage.User{Username: "owner", Role: "viewer"}
	worker.db.Create(&owner)
	worker.db.Model(&project).Update("owner_id", owner.ID)
	if reason := worker.personalReason(context.Background(), deliveries[0]); reason != "subscription_unavailable" {
		t.Fatal("revoked access accepted", reason)
	}
	deliver(t, worker)
	worker.db.First(&deliveries[0], "id = ?", deliveries[0].ID)
	if deliveries[0].Status != "cancelled" || deliveries[0].AttemptCount != 0 {
		t.Fatal("revoked email attempted")
	}
}

func TestUnsubscribePreservesRulesAndInvalidatesQueue(t *testing.T) {
	worker, project := setupWorker(t, nil)
	profile := addPersonal(t, worker, "personal@example.com")
	event := addEvent(t, worker.db, project, "failed", "", false, false)
	discover(t, worker)
	var delivery storage.NotificationDelivery
	worker.db.First(&delivery)
	token, err := UnsubscribeToken(worker.tokenKey, profile.UserID, project.ID, profile.EmailVersion)
	if err != nil {
		t.Fatal(err)
	}
	unsubscribe := func(token, scope string) error {
		return storage.UserTransaction(worker.db, func(tx *gorm.DB) error { return Unsubscribe(tx, worker.tokenKey, token, scope) })
	}
	if err := unsubscribe(token, "project"); err != nil {
		t.Fatal(err)
	}
	var rule storage.NotificationSubscription
	worker.db.First(&rule)
	if rule.Mode != "off" || rule.AfterEventID != event.ID {
		t.Fatal(rule)
	}
	if worker.personalReason(context.Background(), delivery) == "" {
		t.Fatal("queued email survived project off")
	}
	if err := unsubscribe(token, "all"); err != nil {
		t.Fatal(err)
	}
	worker.db.First(&profile, "user_id = ?", profile.UserID)
	if profile.Enabled || !profile.Subscribed || len(profile.Events) != 2 {
		t.Fatal("mute discarded preferences")
	}
	if err := unsubscribe(token+"x", "all"); err == nil {
		t.Fatal("modified token accepted")
	}
	worker.db.Model(&profile).Update("email_version", profile.EmailVersion+1)
	if err := unsubscribe(token, "all"); err == nil {
		t.Fatal("old email token accepted")
	}
}

func TestPersonalQueueInvalidAfterMuteAndReenable(t *testing.T) {
	worker, project := setupWorker(t, nil)
	profile := addPersonal(t, worker, "personal@example.com")
	addEvent(t, worker.db, project, "failed", "", false, false)
	discover(t, worker)
	var delivery storage.NotificationDelivery
	worker.db.First(&delivery)
	profile.Revision += 2
	worker.db.Save(&profile)
	if worker.personalReason(context.Background(), delivery) == "" {
		t.Fatal("queued email revived")
	}
	worker.db.Delete(&storage.User{}, profile.UserID)
	if worker.personalReason(context.Background(), delivery) == "" {
		t.Fatal("deleted user accepted")
	}
}

func TestVerificationMessageAndNormalization(t *testing.T) {
	worker, _ := setupWorker(t, nil)
	address, receipts := smtpFixture(t, false)
	worker.settings.SMTP.Address = address
	worker.settings.SMTP.TLS = "none"
	worker.settings.SMTP.From = "builder@example.com"
	token, err := RandomToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.SendVerification(context.Background(), "user@example.com", token); err != nil {
		t.Fatal(err)
	}
	select {
	case receipt := <-receipts:
		if !strings.Contains(receipt.message, "/email/confirm#token=3D") {
			t.Fatal("verification link missing")
		}
	case <-time.After(time.Second):
		t.Fatal("email missing")
	}
	email, err := NormalizeEmail(" User@Example.com ")
	if err != nil || email != "user@example.com" {
		t.Fatal(email, err)
	}
	for _, value := range []string{"Name <a@example.com>", "a@example.com\r\nBcc: victim@example.com", ""} {
		if _, err := NormalizeEmail(value); err == nil {
			t.Fatal("invalid address accepted")
		}
	}
}
