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

func TestGiteaDeliveryUpgradeAndRollbackPreserveBuilds(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "gitea.db"))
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
	if err := migrator.Migrate(12); err != nil {
		t.Fatal(err)
	}
	project := storage.Project{Name: "preserved", RepoURL: "https://git.example/team/repo.git", WebhookSecret: "keep-secret"}
	if err := db.Omit("AllowGitCredentialsInBuild", "IgnoreHAProxyErrors", "PreStartCommand", "RollbackCommand", "CommandTimeoutSeconds", "Icon", "GoProxy", "GoNoProxy", "GoNoSumDB").Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	build := storage.Build{ProjectID: project.ID, CommitSHA: "preserved-commit", Ref: "main", Status: "success", Priority: "normal"}
	if err := db.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	delivery := storage.GiteaDelivery{BuildID: build.ID, Status: "success", RepoHash: "hash", SettingsHash: "settings", Succeeded: true, Attempts: 1, NextAttemptAt: time.Now().UTC()}
	if err := db.Create(&delivery).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(-1); err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasTable(&storage.GiteaDelivery{}) {
		t.Fatal("down left delivery table")
	}
	var preserved storage.Build
	if err := db.Preload("Project").First(&preserved, build.ID).Error; err != nil || preserved.CommitSHA != build.CommitSHA || preserved.Project.WebhookSecret != "keep-secret" {
		t.Fatal("down lost old data", err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&delivery).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&build).Error; err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&storage.GiteaDelivery{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("deleted build left delivery checkpoint", err)
	}
}
