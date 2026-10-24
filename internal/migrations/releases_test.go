package migrations

import (
	"path/filepath"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"gitea-builder/internal/storage"
)

func TestReleasesUpgradeRollbackPreservesProjectsAndBuilds(t *testing.T) {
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
	if err := migrator.Migrate(7); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO projects(id,name,repo_url,webhook_secret,deploy_targets) VALUES(1,'legacy','https://example.org/repo','encrypted','[]')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO builds(id,project_id,commit_sha,ref,status,priority) VALUES(1,1,'abc','main','success','normal')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	release := storage.Release{ProjectID: 1, BuildID: 1, ArtifactBuildID: 1, CommitSHA: "abc", Status: "success", Artifacts: []storage.Artifact{{Path: "app", SHA256: "hash", Size: 3}}, Targets: []storage.ReleaseTarget{{Host: "host", Status: "success"}}}
	if err := db.Omit("Pinned", "ArtifactsExpiredAt", "Environment").Create(&release).Error; err != nil {
		t.Fatal(err)
	}
	var loaded storage.Release
	if err := db.First(&loaded).Error; err != nil || len(loaded.Targets) != 1 || loaded.Targets[0].Host != "host" {
		t.Fatal(loaded, err)
	}
	if err := migrator.Steps(-1); err != nil {
		t.Fatal(err)
	}
	var project storage.Project
	if err := db.First(&project).Error; err != nil || project.WebhookSecret != "encrypted" {
		t.Fatal(project, err)
	}
	var build storage.Build
	if err := db.First(&build).Error; err != nil || build.CommitSHA != "abc" {
		t.Fatal(build, err)
	}
	if db.Migrator().HasTable(&storage.Release{}) {
		t.Fatal("release table survived rollback")
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
}
