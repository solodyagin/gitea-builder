package migrations

import (
	"path/filepath"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"gitea-builder/internal/storage"
)

func TestZitadelUpgradeAndRollbackPreserveLocalAccounts(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "upgrade.db"))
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
	if err := migrator.Steps(5); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO users(username,password_hash,role) VALUES ('existing','keep-hash','admin')").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	var user storage.User
	if err := db.First(&user).Error; err != nil || user.Username != "existing" || user.PasswordHash != "keep-hash" || user.ZitadelIssuer != "" || user.ZitadelSubject != "" {
		t.Fatal(user, err)
	}
	if err := db.Exec("UPDATE users SET zitadel_issuer = 'https://identity.example', zitadel_subject = 'subject'").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(-1); err != nil {
		t.Fatal(err)
	}
	var passwordHash string
	if err := db.Raw("SELECT password_hash FROM users WHERE username = 'existing'").Scan(&passwordHash).Error; err != nil || passwordHash != "keep-hash" {
		t.Fatal(passwordHash, err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
}
