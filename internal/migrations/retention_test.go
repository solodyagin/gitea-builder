package migrations

import (
	"path/filepath"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"gitea-builder/internal/storage"
)

func TestRetentionUpgradeDownPreservesReleaseAndHistory(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "retention.db"))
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
	if err := migrator.Migrate(8); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`INSERT INTO projects(id,name,repo_url,webhook_secret) VALUES(1,'old','https://example.org/repo','encrypted')`,
		`INSERT INTO builds(id,project_id,commit_sha,ref,status,priority) VALUES(1,1,'abc','main','success','normal')`,
		`INSERT INTO releases(id,project_id,build_id,artifact_build_id,commit_sha,status,artifacts,targets) VALUES(1,1,1,1,'abc','success','[]','[]')`,
	} {
		if err := db.Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	var release storage.Release
	if err := db.First(&release, 1).Error; err != nil || release.Pinned || release.ArtifactsExpiredAt != nil {
		t.Fatal(release, err)
	}
	if err := db.Model(&release).Update("pinned", true).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(-1); err != nil {
		t.Fatal(err)
	}
	var commit string
	if err := db.Raw("SELECT commit_sha FROM releases WHERE id=1").Scan(&commit).Error; err != nil || commit != "abc" {
		t.Fatal("history lost", commit, err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
}
