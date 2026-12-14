//go:build e2e

package migrations

import (
	"os"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	postgres "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"gitea-builder/internal/storage"
)

func TestBuildCachePostgresUpgradeDown(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN must point to an isolated PostgreSQL database")
	}
	db, err := storage.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	connection, _ := db.DB()
	defer connection.Close()
	source, err := iofs.New(files, "postgres")
	if err != nil {
		t.Fatal(err)
	}
	driver, err := postgres.WithInstance(connection, &postgres.Config{})
	if err != nil {
		t.Fatal(err)
	}
	migrator, err := migrate.NewWithInstance("iofs", source, "postgres", driver)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrator.Migrate(15); err != nil {
		t.Fatal(err)
	}
	project := storage.Project{Name: "existing-cache-project", RepoURL: "https://example.org/repo", WebhookSecret: "encrypted"}
	if err := db.Omit("AllowGitCredentialsInBuild", "IgnoreHAProxyErrors", "PreStartCommand", "RollbackCommand", "CommandTimeoutSeconds", "Icon").Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := migrator.Steps(1); err != nil {
			t.Fatal(err)
		}
		cache := storage.BuildCache{ProjectID: project.ID, VolumeName: "cache-fixture", LastUsedAt: time.Now().UTC().Truncate(time.Microsecond)}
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
		var savedProject storage.Project
		if err := db.First(&savedProject, project.ID).Error; err != nil || savedProject.Name != project.Name || savedProject.WebhookSecret != project.WebhookSecret {
			t.Fatal(savedProject, err)
		}
	}
}
