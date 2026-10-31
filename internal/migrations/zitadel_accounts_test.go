package migrations

import (
	"path/filepath"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

func checkZitadelAccountsMigration(t *testing.T, db *gorm.DB, migrator *migrate.Migrate) {
	t.Helper()
	if err := migrator.Migrate(16); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO users(username,password_hash,role) VALUES ('existing-identity-admin','keep-hash','admin')").Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrator.Steps(1); err != nil {
			t.Fatal(err)
		}
		identity := storage.DisabledZitadelIdentity{Issuer: "https://identity.example", Subject: "blocked-subject"}
		if err := db.Create(&identity).Error; err != nil {
			t.Fatal(err)
		}
		if err := storage.UserTransaction(db, func(transaction *gorm.DB) error {
			return storage.DisableIdentity(transaction, storage.User{ZitadelIssuer: identity.Issuer, ZitadelSubject: identity.Subject})
		}); err != nil {
			t.Fatal(err)
		}
		var count int64
		if err := db.Model(&storage.DisabledZitadelIdentity{}).Count(&count).Error; err != nil || count != 1 {
			t.Fatal(count, err)
		}
		if err := migrator.Steps(-1); err != nil {
			t.Fatal(err)
		}
		var user storage.User
		if err := db.Where("username = ?", "existing-identity-admin").First(&user).Error; err != nil || user.PasswordHash != "keep-hash" {
			t.Fatal(user, err)
		}
	}
}

func TestZitadelAccountsUpgradeDown(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "identities.db"))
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
	checkZitadelAccountsMigration(t, db, migrator)
}
