package migrations

import (
	"path/filepath"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"gitea-builder/internal/storage"
)

func TestGoModuleSettingsUpgradeDownPreservesProject(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "git.db"))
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
	if err := migrator.Migrate(14); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO projects(id,name,repo_url,webhook_secret) VALUES(1,'old','https://example.org/repo','encrypted')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	var project storage.Project
	if err := db.First(&project, 1).Error; err != nil || (project.GoProxy != "" || project.GoNoProxy != "" || project.GoNoSumDB != "") || project.WebhookSecret != "encrypted" {
		t.Fatal("existing project changed", err)
	}
	if err := db.Model(&project).Updates(map[string]any{"go_proxy": "https://proxy.example.org", "go_no_proxy": "none", "go_no_sum_db": "private.example.org/*"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(-1); err != nil {
		t.Fatal(err)
	}
	var repositoryURL string
	if err := db.Raw("SELECT repo_url FROM projects WHERE id=1").Scan(&repositoryURL).Error; err != nil || repositoryURL != "https://example.org/repo" {
		t.Fatal("project lost", err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&project, 1).Error; err != nil || (project.GoProxy != "" || project.GoNoProxy != "" || project.GoNoSumDB != "") {
		t.Fatal("incorrect default after reapplying migration", err)
	}
}
