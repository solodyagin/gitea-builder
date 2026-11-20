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

func TestServerDescriptionsUpgradeDown(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "descriptions.db"))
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
	checkServerDescriptionsMigration(t, db, migrator)
}

func checkServerDescriptionsMigration(t *testing.T, db *gorm.DB, migrator *migrate.Migrate) {
	t.Helper()
	if err := migrator.Migrate(23); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO deploy_servers(id,name,host,port,"user",ssh_key) VALUES(1,'old','example.org',22,'deploy','encrypted')`).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrator.Steps(1); err != nil {
			t.Fatal(err)
		}
		var server storage.DeployServer
		if err := db.First(&server, 1).Error; err != nil || server.Description != "" || server.SSHKey != "encrypted" {
			t.Fatal("default or existing data changed", err)
		}
		if err := db.Model(&server).Update("description", "Production\nОсновной сервер").Error; err != nil {
			t.Fatal(err)
		}
		if err := db.First(&server, 1).Error; err != nil || server.Description != "Production\nОсновной сервер" {
			t.Fatal("description not saved", err)
		}
		if err := migrator.Steps(-1); err != nil {
			t.Fatal(err)
		}
		var key string
		if err := db.Raw("SELECT ssh_key FROM deploy_servers WHERE id=1").Scan(&key).Error; err != nil || key != "encrypted" {
			t.Fatal("server lost on down", err)
		}
	}
}
