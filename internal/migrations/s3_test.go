package migrations

import (
	"path/filepath"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"gitea-builder/internal/storage"
)

func TestS3MigrationPreservesSSHAndSupportsRollback(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "migration.db"))
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	src, err := iofs.New(files, "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	driver, err := sqlite.WithInstance(sqlDB, &sqlite.Config{})
	if err != nil {
		t.Fatal(err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "sqlite", driver)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Migrate(3); err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(`INSERT INTO deploy_servers (id,name,host,port,"user",ssh_key) VALUES (1,'existing','host',22,'deploy','ciphertext')`).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(`INSERT INTO projects (id,name,repo_url,webhook_secret,deploy_server_id) VALUES (1,'existing','https://example.org/repo','secret',1)`).Error; err != nil {
		t.Fatal(err)
	}
	if err = m.Migrate(4); err != nil {
		t.Fatal(err)
	}
	var s storage.DeployServer
	if err = db.First(&s, 1).Error; err != nil || s.Kind != "ssh" || s.SSHKey != "ciphertext" {
		t.Fatal("SSH changed", err)
	}
	if err = db.Exec(`INSERT INTO deploy_servers (id,name,kind,host,port,"user",ssh_key) VALUES (2,'s3','s3','',22,'','')`).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(`INSERT INTO projects (id,name,repo_url,webhook_secret,deploy_server_id) VALUES (2,'s3','https://example.org/repo','secret',2)`).Error; err != nil {
		t.Fatal(err)
	}
	if err = m.Steps(-1); err != nil {
		t.Fatal(err)
	}
	var projects []storage.Project
	if err = db.Order("id").Find(&projects).Error; err != nil || len(projects) != 2 || projects[0].DeployServerID == nil || *projects[0].DeployServerID != 1 || projects[1].DeployServerID != nil {
		t.Fatal("rollback damaged project data", err)
	}
}
