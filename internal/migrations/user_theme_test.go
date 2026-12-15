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

func TestUserThemeUpgradeDown(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "user-theme.db"))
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
	checkUserThemeMigration(t, db, migrator)
}

// checkUserThemeMigration проверяет тему по умолчанию и сохранение пользователя при up/down.
func checkUserThemeMigration(t *testing.T, db *gorm.DB, migrator *migrate.Migrate) {
	t.Helper()
	if err := migrator.Migrate(28); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO users(id,username,role,password_hash) VALUES(1,'existing','viewer','preserved')`).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrator.Steps(1); err != nil {
			t.Fatal(err)
		}
		var user storage.User
		if err := db.First(&user, 1).Error; err != nil || user.Theme != "" || user.PasswordHash != "preserved" {
			t.Fatal("default or user changed", err)
		}
		if err := db.Model(&user).Update("theme", "dark").Error; err != nil {
			t.Fatal(err)
		}
		if err := db.First(&user, 1).Error; err != nil || user.Theme != "dark" {
			t.Fatal("theme not saved", err)
		}
		if err := migrator.Steps(-1); err != nil {
			t.Fatal(err)
		}
		var hash string
		if err := db.Raw("SELECT password_hash FROM users WHERE id=1").Scan(&hash).Error; err != nil || hash != "preserved" {
			t.Fatal("user lost on down", err)
		}
		if db.Migrator().HasColumn("users", "theme") {
			t.Fatal("theme remains after down")
		}
	}
}
