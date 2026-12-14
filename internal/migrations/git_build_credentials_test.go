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

func TestGitBuildCredentialsUpgradeDown(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "git-build.db"))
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
	checkGitBuildCredentialsMigration(t, db, migrator)
}

// checkGitBuildCredentialsMigration проверяет значение по умолчанию и сохранение credentials при up/down.
func checkGitBuildCredentialsMigration(t *testing.T, db *gorm.DB, migrator *migrate.Migrate) {
	t.Helper()
	if err := migrator.Migrate(26); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO projects(id,name,repo_url,webhook_secret,git_credentials) VALUES(1,'old','https://example.org/repo.git','encrypted-secret','encrypted-credentials')`).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrator.Steps(1); err != nil {
			t.Fatal(err)
		}
		var project storage.Project
		if err := db.First(&project, 1).Error; err != nil || project.AllowGitCredentialsInBuild || project.GitCredentials != "encrypted-credentials" {
			t.Fatal("default or credentials changed", err)
		}
		if err := db.Model(&project).Update("allow_git_credentials_in_build", true).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.First(&project, 1).Error; err != nil || !project.AllowGitCredentialsInBuild {
			t.Fatal("authorization not saved", err)
		}
		if err := migrator.Steps(-1); err != nil {
			t.Fatal(err)
		}
		var credentials string
		if err := db.Raw("SELECT git_credentials FROM projects WHERE id=1").Scan(&credentials).Error; err != nil || credentials != "encrypted-credentials" {
			t.Fatal("credentials lost on down", err)
		}
		if db.Migrator().HasColumn("projects", "allow_git_credentials_in_build") {
			t.Fatal("authorization column remains after down")
		}
	}
}
