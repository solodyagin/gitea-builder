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

func TestArtifactPublicationUpgradeDown(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "publication.db"))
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
	checkArtifactPublicationMigration(t, db, migrator)
}

// checkArtifactPublicationMigration проверяет сохранение проекта и каскадное удаление публикации.
func checkArtifactPublicationMigration(t *testing.T, db *gorm.DB, migrator *migrate.Migrate) {
	t.Helper()
	if err := migrator.Migrate(27); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO projects(id,name,repo_url,webhook_secret) VALUES(1,'old','https://example.org/repo.git','encrypted')").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&storage.ArtifactPublication{ProjectID: 1}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(-1); err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasTable(&storage.ArtifactPublication{}) {
		t.Fatal("publication table remains")
	}
	var project storage.Project
	if err := db.First(&project, 1).Error; err != nil || project.Name != "old" {
		t.Fatal("project lost", err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&storage.ArtifactPublication{ProjectID: 1}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&project).Error; err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&storage.ArtifactPublication{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("publication remains after deleting project", err)
	}
}
