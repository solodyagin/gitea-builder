package migrations

import (
	"path/filepath"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"gitea-builder/internal/storage"
)

func TestEnvironmentsUpgradeDownPreservesLegacyData(t *testing.T) {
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
	if err := migrator.Migrate(10); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO projects(id,name,repo_url,webhook_secret) VALUES(1,'old','https://example.org/repo','encrypted')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO builds(id,project_id,commit_sha,ref,status,priority) VALUES(1,1,'abc','main','success','normal')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO releases(id,project_id,build_id,artifact_build_id,status,commit_sha,artifacts,targets) VALUES(1,1,1,1,'success','abc','[]','[]')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	var project storage.Project
	if err := db.First(&project, 1).Error; err != nil || project.Environments != nil || project.WebhookSecret != "encrypted" {
		t.Fatal("existing project changed", err)
	}

	var build storage.Build
	if err := db.First(&build, 1).Error; err != nil || build.Environment != "" || build.Promotion {
		t.Fatal("incorrect legacy build defaults", err)
	}
	if err := db.Exec(`UPDATE builds SET environment='production',promotion=TRUE WHERE id=1`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO builds(id,project_id,commit_sha,ref,status,priority,environment) VALUES(2,1,'abc','main','pending','normal','staging'),(3,1,'abc','main','pending','normal','production')`).Error; err != nil {
		t.Fatal("pending index ignored environment", err)
	}
	down, err := files.ReadFile("sqlite/000011_environments.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(string(down)).Error; err == nil {
		t.Fatal("downgrade accepted conflicting pending jobs")
	}
	if !db.Migrator().HasColumn(&storage.Build{}, "environment") {
		t.Fatal("failed downgrade removed environment data")
	}
	if err := db.Exec("UPDATE builds SET status='cancelled' WHERE status='pending'").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(-1); err != nil {
		t.Fatal(err)
	}
	var repositoryURL string
	if err := db.Raw("SELECT repo_url FROM projects WHERE id=1").Scan(&repositoryURL).Error; err != nil || repositoryURL != "https://example.org/repo" {
		t.Fatal("project lost", err)
	}
	var count int64
	if err := db.Raw("SELECT COUNT(*) FROM releases WHERE id=1").Scan(&count).Error; err != nil || count != 1 {
		t.Fatal("release history lost", err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&build, 1).Error; err != nil || build.Environment != "" || build.Promotion {
		t.Fatal("incorrect defaults after reapplying migration", err)
	}
}
