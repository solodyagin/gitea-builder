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

func TestProjectIconsUpgradeDown(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "icons.db"))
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
	checkProjectIconsMigration(t, db, migrator)
}

func checkProjectIconsMigration(t *testing.T, db *gorm.DB, migrator *migrate.Migrate) {
	t.Helper()
	if err := migrator.Migrate(18); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO projects(id,name,repo_url,webhook_secret) VALUES(1,'old','https://example.org/repo','encrypted')`).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrator.Steps(1); err != nil {
			t.Fatal(err)
		}
		var project storage.Project
		if err := db.First(&project, 1).Error; err != nil || project.Icon != "" || project.WebhookSecret != "encrypted" || project.Name != "old" {
			t.Fatal("existing project changed", err)
		}
		if err := db.Model(&project).Update("icon", "data:image/png;base64,fixture").Error; err != nil {
			t.Fatal(err)
		}
		if err := db.First(&project, 1).Error; err != nil || project.Icon != "data:image/png;base64,fixture" {
			t.Fatal("icon not saved", err)
		}
		if err := migrator.Steps(-1); err != nil {
			t.Fatal(err)
		}
		var repositoryURL string
		if err := db.Raw("SELECT repo_url FROM projects WHERE id=1").Scan(&repositoryURL).Error; err != nil || repositoryURL != "https://example.org/repo" {
			t.Fatal("project lost on down", err)
		}
	}
}
