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

func TestDeployCommandsUpgradeDown(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "commands.db"))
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
	checkDeployCommandsMigration(t, db, migrator)
}

func checkDeployCommandsMigration(t *testing.T, db *gorm.DB, migrator *migrate.Migrate) {
	t.Helper()
	if err := migrator.Migrate(19); err != nil {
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
		if err := db.First(&project, 1).Error; err != nil || project.PreStartCommand != "" || project.RollbackCommand != "" || project.CommandTimeoutSeconds != 300 || project.WebhookSecret != "encrypted" || project.Name != "old" {
			t.Fatal("existing project changed", err)
		}
		if err := db.Model(&project).Updates(map[string]any{"pre_start_command": "prepare", "rollback_command": "undo", "command_timeout_seconds": 900}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.First(&project, 1).Error; err != nil || project.PreStartCommand != "prepare" || project.RollbackCommand != "undo" || project.CommandTimeoutSeconds != 900 {
			t.Fatal("commands not saved", err)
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
