package migrations

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

func TestBuildArtifactManifestsUpgradeDown(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "manifests.db"))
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
	checkBuildArtifactManifestsMigration(t, db, migrator)
}

// checkBuildArtifactManifestsMigration проверяет перенос исходного SSH-манифеста без файлов и сохранность истории при down.
func checkBuildArtifactManifestsMigration(t *testing.T, db *gorm.DB, migrator *migrate.Migrate) {
	t.Helper()
	if err := migrator.Migrate(24); err != nil {
		t.Fatal(err)
	}
	project := storage.Project{Name: "manifest", RepoURL: "https://example.org/repo.git", TargetBranch: "main"}
	if err := db.Omit("AllowGitCredentialsInBuild").Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	var builds []storage.Build
	for range 4 {
		build := storage.Build{ProjectID: project.ID, Ref: "main", Status: "success", Priority: "normal"}
		if err := db.Create(&build).Error; err != nil {
			t.Fatal(err)
		}
		builds = append(builds, build)
	}
	expected := []storage.Artifact{{Path: "nested/app", Size: 6, SHA256: "original"}}
	releases := []storage.Release{
		{ProjectID: project.ID, BuildID: builds[0].ID, ArtifactBuildID: builds[0].ID, Status: "success", Artifacts: expected, Targets: []storage.ReleaseTarget{}},
		{ProjectID: project.ID, BuildID: builds[1].ID, ArtifactBuildID: builds[0].ID, Status: "failed", Artifacts: []storage.Artifact{{Path: "newer-copy"}}, Targets: []storage.ReleaseTarget{}},
		{ProjectID: project.ID, BuildID: builds[3].ID, ArtifactBuildID: builds[3].ID, Status: "failed", Artifacts: []storage.Artifact{}, Targets: []storage.ReleaseTarget{}},
	}
	for index := range releases {
		if err := db.Create(&releases[index]).Error; err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := migrator.Steps(1); err != nil {
			t.Fatal(err)
		}
		var manifests []storage.BuildArtifactManifest
		if err := db.Find(&manifests).Error; err != nil || len(manifests) != 1 {
			t.Fatal(manifests, err)
		}
		if manifests[0].BuildID != builds[0].ID || !reflect.DeepEqual(manifests[0].Artifacts, expected) {
			t.Fatal("source snapshot lost", manifests)
		}
		// S3/сборки без релиза получают манифест при первом обращении, не во время SQL-миграции.
		manifest := storage.BuildArtifactManifest{BuildID: builds[2].ID, Artifacts: expected}
		if err := db.Create(&manifest).Error; err != nil {
			t.Fatal(err)
		}
		if err := migrator.Steps(-1); err != nil {
			t.Fatal(err)
		}
		if db.Migrator().HasTable(&storage.BuildArtifactManifest{}) {
			t.Fatal("manifest table remains after down")
		}
		var saved []storage.Release
		if err := db.Order("id").Find(&saved).Error; err != nil || len(saved) != 3 || !reflect.DeepEqual(saved[0].Artifacts, expected) {
			t.Fatal("release history changed", saved, err)
		}
		var count int64
		if err := db.Model(&storage.Build{}).Count(&count).Error; err != nil || count != 4 {
			t.Fatal("builds lost on down", count, err)
		}
	}
}
