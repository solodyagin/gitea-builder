//go:build e2e

package storage_test

import (
	"os"
	"testing"

	"gitea-builder/internal/migrations"
	"gitea-builder/internal/storage"
)

func TestBuildArtifactsPostgresPersistence(t *testing.T) {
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
	if err := migrations.Up(db, "postgres"); err != nil {
		t.Fatal(err)
	}
	other, err := storage.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	otherConnection, _ := other.DB()
	defer otherConnection.Close()
	project := storage.Project{Name: "manifest-concurrent", RepoURL: "https://example.org/repo.git", TargetBranch: "main"}
	if err := db.Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	build := storage.Build{ProjectID: project.ID, Ref: "main", Status: "success", Priority: "normal"}
	if err := db.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	checkBuildArtifactsPersistence(t, db, other, build)
}
