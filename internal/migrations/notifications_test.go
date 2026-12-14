package migrations

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"gitea-builder/internal/storage"
)

func TestNotificationsUpgradeAndDownPreserveHistory(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "notifications.db"))
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	source, err := iofs.New(files, "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	driver, err := sqlite.WithInstance(sqlDB, &sqlite.Config{})
	if err != nil {
		t.Fatal(err)
	}
	migrator, err := migrate.NewWithInstance("iofs", source, "sqlite", driver)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrator.Migrate(13); err != nil {
		t.Fatal(err)
	}
	project := storage.Project{Name: "preserved", RepoURL: "https://example.org/repo.git", WebhookSecret: "keep-secret"}
	if err := db.Omit("AllowGitCredentialsInBuild", "IgnoreHAProxyErrors", "PreStartCommand", "RollbackCommand", "CommandTimeoutSeconds", "Icon", "GoProxy", "GoNoProxy", "GoNoSumDB").Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	build := storage.Build{ProjectID: project.ID, CommitSHA: "preserved-sha", Status: "failed", Ref: "main", Priority: "normal"}
	if err := db.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	event := storage.BuildEvent{BuildID: build.ID, EventType: "failed"}
	if err := db.Create(&event).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	var cursor storage.NotificationCursor
	if err := db.First(&cursor, 1).Error; err != nil || cursor.LastEventID != event.ID {
		t.Fatal("upgrade would replay old events", err)
	}
	rule := storage.NotificationRule{ProjectID: project.ID, Channel: "operations", Events: []string{"build.failed"}, Enabled: true}
	if err := db.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	delivery := storage.NotificationDelivery{ID: "delivery", ProjectID: project.ID, RuleID: &rule.ID, BuildEventID: &event.ID, BuildID: &build.ID, Channel: "operations", Event: "build.failed", Status: "pending", NextAttemptAt: now, CreatedAt: now, Payload: "{}"}
	if err := db.Omit("Kind", "RecipientID", "EmailVersion", "PreferenceHash").Create(&delivery).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&storage.NotificationAttempt{DeliveryID: delivery.ID, Number: 1, StatusCode: 503, CreatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&rule).Error; err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&storage.NotificationDelivery{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatal("deleting subscription lost history", err)
	}
	if err := migrator.Steps(-1); err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasTable(&storage.NotificationDelivery{}) || db.Migrator().HasTable(&storage.NotificationRule{}) || db.Migrator().HasTable(&storage.NotificationCursor{}) || db.Migrator().HasTable(&storage.NotificationAttempt{}) {
		t.Fatal("down left notification tables")
	}
	var preserved storage.Build
	if err := db.Preload("Project").First(&preserved, build.ID).Error; err != nil || preserved.Project.WebhookSecret != "keep-secret" || preserved.CommitSHA != build.CommitSHA {
		t.Fatal("down changed old data", err)
	}
	if err := db.Model(&storage.BuildEvent{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatal("down lost queue events", err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	if err := db.Omit("Kind", "RecipientID", "EmailVersion", "PreferenceHash").Create(&delivery).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&storage.NotificationAttempt{DeliveryID: delivery.ID, Number: 1, StatusCode: 503, CreatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&delivery).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&storage.NotificationAttempt{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("attempt rows not cascaded", err)
	}
}
