package migrations

import (
	"path/filepath"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"gitea-builder/internal/storage"
)

func TestUpgradePreservesExistingUsersAndProjects(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "upgrade.db"))
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	src, err := iofs.New(files, "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	driver, err := sqlite.WithInstance(sqlDB, &sqlite.Config{})
	if err != nil {
		t.Fatal(err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "sqlite", driver)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Steps(1); err != nil {
		t.Fatal(err)
	}
	if err = db.Exec("INSERT INTO users (username,password_hash,role) VALUES ('existing','stored-hash','operator')").Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Exec("INSERT INTO projects (name,repo_url,webhook_secret) VALUES ('existing','https://example.org/repo','stored-secret')").Error; err != nil {
		t.Fatal(err)
	}
	if err = Up(db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	var u storage.User
	var p storage.Project
	if err = db.First(&u).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.First(&p).Error; err != nil {
		t.Fatal(err)
	}
	if u.Role != "operator" || u.PasswordHash != "stored-hash" || u.CanCreateProjects || u.CanCancelSharedTasks || u.CanStopSharedBuilds {
		t.Fatal("existing user changed")
	}
	if p.OwnerID != nil || p.WebhookSecret != "stored-secret" {
		t.Fatal("existing project changed")
	}
	if err = Up(db, "sqlite"); err != nil {
		t.Fatal("migration not idempotent", err)
	}
}
