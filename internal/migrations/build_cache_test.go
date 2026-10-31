package migrations

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"gitea-builder/internal/storage"
)

func TestBuildCacheUpgradeDownPreservesProject(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "cache.db"))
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
	if err := migrator.Migrate(15); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO projects(id,name,repo_url,webhook_secret) VALUES(1,'existing','https://example.org/repo','encrypted')`).Error; err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := migrator.Steps(1); err != nil {
			t.Fatal(err)
		}
		cache := storage.BuildCache{ProjectID: 1, VolumeName: "cache-fixture", LastUsedAt: time.Now().UTC()}
		if err := db.Create(&cache).Error; err != nil {
			t.Fatal(err)
		}
		var saved storage.BuildCache
		if err := db.First(&saved).Error; err != nil || saved.VolumeName != cache.VolumeName || !saved.LastUsedAt.Equal(cache.LastUsedAt) {
			t.Fatal(saved, err)
		}
		if err := migrator.Steps(-1); err != nil {
			t.Fatal(err)
		}
		var project storage.Project
		if err := db.First(&project).Error; err != nil || project.Name != "existing" || project.WebhookSecret != "encrypted" {
			t.Fatal(project, err)
		}
	}
}
