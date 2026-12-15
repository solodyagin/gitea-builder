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

func TestUpdatePublicationUpgradeDown(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "updates.db"))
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
	checkUpdatePublicationMigration(t, db, migrator)
}

// checkUpdatePublicationMigration проверяет up/down, сохранение прежних настроек и каскадное удаление.
func checkUpdatePublicationMigration(t *testing.T, db *gorm.DB, migrator *migrate.Migrate) {
	t.Helper()
	if err := migrator.Migrate(29); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO projects(id,name,repo_url,webhook_secret) VALUES(1,'existing','https://example.org/repo.git','encrypted')").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&storage.ArtifactPublication{ProjectID: 1, Enabled: true, Path: "application", TokenHash: "existing"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&storage.UpdatePublication{ProjectID: 1, Revision: 1}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(-1); err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasTable(&storage.UpdatePublication{}) || db.Migrator().HasTable(&storage.UpdateBundle{}) {
		t.Fatal("update tables remain")
	}
	var previous storage.ArtifactPublication
	if err := db.First(&previous, 1).Error; err != nil || previous.TokenHash != "existing" || previous.Path != "application" || !previous.Enabled {
		t.Fatal("previous publication changed", err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&storage.UpdatePublication{ProjectID: 1, Revision: 1}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DELETE FROM projects WHERE id = 1").Error; err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&storage.UpdatePublication{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("orphan publication", err)
	}
}
