package testutil

import (
	"path/filepath"
	"testing"

	"gorm.io/gorm"

	"gitea-builder/internal/migrations"
	"gitea-builder/internal/storage"
)

// DB создаёт изолированную SQLite-базу с миграциями и закрывает её после теста.
func DB(t testing.TB) *gorm.DB {
	t.Helper()
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err = migrations.Up(db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { sqlDB.Close() })
	return db
}

// Project сохраняет минимальный проект для тестовых сборок.
func Project(t testing.TB, db *gorm.DB) storage.Project {
	t.Helper()
	project := storage.Project{Name: "test", RepoURL: "https://example.com/test.git", TargetBranch: "main", BuildCommand: "make clean && make all", ArtifactGlob: "*"}
	if err := db.Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	return project
}
