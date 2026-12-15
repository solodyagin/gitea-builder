package migrations

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

func TestPersonalNotificationsUpgradeDown(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "manifests.db"))
	if err != nil {
		t.Fatal(err)
	}
	connection, _ := db.DB()
	defer connection.Close()
	source, err := iofs.New(files, "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	driver, err := sqlite.WithInstance(connection, &sqlite.Config{})
	if err != nil {
		t.Fatal(err)
	}
	migrator, err := migrate.NewWithInstance("iofs", source, "sqlite", driver)
	if err != nil {
		t.Fatal(err)
	}
	checkPersonalNotificationsMigration(t, db, migrator)
}

// checkPersonalNotificationsMigration проверяет уникальность адресов и сохранность прежнего outbox при up/down.
func checkPersonalNotificationsMigration(t *testing.T, db *gorm.DB, migrator *migrate.Migrate) {
	t.Helper()
	if err := migrator.Migrate(25); err != nil {
		t.Fatal(err)
	}
	project := storage.Project{Name: "preserved", RepoURL: "https://example.com/repo.git", TargetBranch: "main"}
	if err := db.Omit("AllowGitCredentialsInBuild").Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	user := storage.User{Username: "personal", Role: "viewer"}
	if err := db.Omit("Theme").Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	delivery := storage.NotificationDelivery{ID: "preserved", ProjectID: project.ID, Channel: "operations", Event: "build.failed", Status: "pending", CreatedAt: time.Now(), NextAttemptAt: time.Now(), Payload: "{}"}
	if err := db.Omit("Kind", "RecipientID", "EmailVersion", "PreferenceHash").Create(&delivery).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrator.Steps(1); err != nil {
			t.Fatal(err)
		}
		profile := storage.NotificationProfile{UserID: user.ID, Email: "unique@example.com", EmailVersion: 1, Revision: 1, Events: []string{"build.failed"}, Environments: []string{""}}
		if err := db.Create(&profile).Error; err != nil {
			t.Fatal(err)
		}
		rule := storage.NotificationSubscription{UserID: user.ID, ProjectID: project.ID, Mode: "off", Events: []string{}, Environments: []string{}}
		if err := db.Create(&rule).Error; err != nil {
			t.Fatal(err)
		}
		other := storage.User{Username: "other", Role: "viewer"}
		db.Where("username = ?", "other").FirstOrCreate(&other)
		duplicate := profile
		duplicate.UserID = other.ID
		if err := db.Create(&duplicate).Error; err == nil {
			t.Fatal("duplicate email allowed")
		}
		if err := migrator.Steps(-1); err != nil {
			t.Fatal(err)
		}
		if db.Migrator().HasTable(&storage.NotificationProfile{}) {
			t.Fatal("personal schema remains")
		}
		columns, err := db.Migrator().ColumnTypes("notification_deliveries")
		if err != nil {
			t.Fatal(err)
		}
		for _, column := range columns {
			if column.Name() == "kind" {
				t.Fatal("personal kind remains")
			}
		}
		var count int64
		if err := db.Table("notification_deliveries").Where("id = ? AND status = ?", "preserved", "pending").Count(&count).Error; err != nil || count != 1 {
			t.Fatal("history lost", err)
		}
	}
}
