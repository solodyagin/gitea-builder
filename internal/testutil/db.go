package testutil

import (
	"path/filepath"
	"testing"

	"gorm.io/gorm"

	"gitea-builder/internal/migrations"
	"gitea-builder/internal/storage"
)

func DB(t testing.TB) *gorm.DB {
	t.Helper()
	db, e := storage.Open("sqlite", filepath.Join(t.TempDir(), "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	if e = migrations.Up(db, "sqlite"); e != nil {
		t.Fatal(e)
	}
	sql, _ := db.DB()
	t.Cleanup(func() { sql.Close() })
	return db
}

func Project(t testing.TB, db *gorm.DB) storage.Project {
	t.Helper()
	p := storage.Project{Name: "test", RepoURL: "https://example.com/test.git", TargetBranch: "main", BuildCommand: "make clean && make all", ArtifactGlob: "*"}
	if e := db.Create(&p).Error; e != nil {
		t.Fatal(e)
	}
	return p
}
