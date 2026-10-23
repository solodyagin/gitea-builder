package migrations

import (
	"path/filepath"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"gitea-builder/internal/storage"
)

func TestDeployTargetsMigrationPreservesLegacyAndRollback(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "upgrade.db"))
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
	if err = m.Migrate(4); err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(`INSERT INTO projects (id,name,repo_url,webhook_secret,deploy_host,deploy_path,service_name) VALUES (1,'legacy','https://example.org/repo','encrypted','app.example.org','/opt/app','app.service')`).Error; err != nil {
		t.Fatal(err)
	}
	if err = m.Up(); err != nil {
		t.Fatal(err)
	}
	var p storage.Project
	if err = db.First(&p, 1).Error; err != nil || len(p.DeployTargets) != 0 || p.DeployHost != "app.example.org" || p.WebhookSecret != "encrypted" {
		t.Fatal("legacy project changed", err, p)
	}
	p.DeployTargets = []storage.DeployTarget{{ServerID: 42, Artifact: "myapp", DeployPath: "/opt/myapp-3001", ServiceName: "myapp@3001.service"}}
	if err = db.Save(&p).Error; err != nil {
		t.Fatal(err)
	}
	var roundtrip storage.Project
	if err = db.First(&roundtrip, 1).Error; err != nil || len(roundtrip.DeployTargets) != 1 {
		t.Fatal("targets lost", err)
	}
	if err = m.Steps(-1); err != nil {
		t.Fatal(err)
	}
	if err = db.First(&p, 1).Error; err != nil || p.DeployHost != "app.example.org" || p.ServiceName != "app.service" {
		t.Fatal("rollback damaged legacy destination", err)
	}
}
