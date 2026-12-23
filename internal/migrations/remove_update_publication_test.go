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

func TestRemoveUpdatePublicationUpgradeDown(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "updates.db"))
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
	checkRemoveUpdatePublicationMigration(t, db, migrator)
}

func checkRemoveUpdatePublicationMigration(t *testing.T, db *gorm.DB, migrator *migrate.Migrate) {
	t.Helper()
	assertRemoved := func() {
		t.Helper()
		version, dirty, err := migrator.Version()
		if err != nil || dirty || version < 31 {
			t.Fatalf("migration state: version=%d dirty=%t err=%v", version, dirty, err)
		}
		if db.Migrator().HasTable("update_publications") || db.Migrator().HasTable("update_bundles") {
			t.Fatal("update tables remain")
		}
	}
	if err := migrator.Up(); err != nil {
		t.Fatal(err)
	}
	assertRemoved()
	if err := migrator.Migrate(30); err != nil {
		t.Fatal(err)
	}

	if err := db.Exec("INSERT INTO projects(id,name,repo_url,webhook_secret) VALUES(1,'existing','https://example.org/repo.git','encrypted')").Error; err != nil {
		t.Fatal(err)
	}
	build := storage.Build{ProjectID: 1, Status: "success"}
	if err := db.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	artifact := storage.Artifact{Path: "application", SHA256: "existing-hash", Size: 12}
	if err := db.Create(&storage.BuildArtifactManifest{BuildID: build.ID, Artifacts: []storage.Artifact{artifact}}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&storage.ArtifactPublication{ProjectID: 1, Enabled: true, Path: artifact.Path, TokenHash: "existing"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO update_publications(project_id, enabled, private_key, active_build_id) VALUES(1, TRUE, 'encrypted-key', ?)", build.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		"INSERT INTO update_bundles(build_id, platform, project_id, artifact_build_id, revision, key_id, binary_path, sha256, manifest, signature) VALUES(?, 'linux-amd64', 1, ?, 1, 'key', ?, ?, ?, ?)",
		build.ID, build.ID, artifact.Path, artifact.SHA256, []byte("{}"), []byte("signature"),
	).Error; err != nil {
		t.Fatal(err)
	}

	if err := migrator.Up(); err != nil {
		t.Fatal(err)
	}
	assertRemoved()
	if err := migrator.Migrate(30); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"update_publications", "update_bundles"} {
		var count int64
		if err := db.Table(table).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("rollback table %s: count=%d err=%v", table, count, err)
		}
	}
	if !db.Migrator().HasIndex("update_bundles", "update_bundles_digest") {
		t.Fatal("rollback did not restore the update bundle index")
	}
	if err := migrator.Up(); err != nil {
		t.Fatal(err)
	}
	assertRemoved()

	var project storage.Project
	if err := db.First(&project, 1).Error; err != nil || project.Name != "existing" || project.WebhookSecret != "encrypted" {
		t.Fatal("project changed", err)
	}
	var savedBuild storage.Build
	if err := db.First(&savedBuild, build.ID).Error; err != nil || savedBuild.Status != build.Status || savedBuild.ProjectID != build.ProjectID {
		t.Fatal("build changed", err)
	}
	var manifest storage.BuildArtifactManifest
	if err := db.First(&manifest, "build_id = ?", build.ID).Error; err != nil || len(manifest.Artifacts) != 1 || manifest.Artifacts[0] != artifact {
		t.Fatal("artifact manifest changed", err)
	}
	var publication storage.ArtifactPublication
	if err := db.First(&publication, 1).Error; err != nil || publication.TokenHash != "existing" || publication.Path != artifact.Path || !publication.Enabled {
		t.Fatal("artifact publication changed", err)
	}
}
