//go:build e2e

package migrations

import (
	"os"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	postgres "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"gitea-builder/internal/storage"
)

func TestRemoveUpdatePublicationPostgresUpgradeDown(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN must point to an isolated PostgreSQL database")
	}
	db, err := storage.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	connection, _ := db.DB()
	defer connection.Close()
	source, err := iofs.New(files, "postgres")
	if err != nil {
		t.Fatal(err)
	}
	driver, err := postgres.WithInstance(connection, &postgres.Config{})
	if err != nil {
		t.Fatal(err)
	}
	migrator, err := migrate.NewWithInstance("iofs", source, "postgres", driver)
	if err != nil {
		t.Fatal(err)
	}
	checkRemoveUpdatePublicationMigration(t, db, migrator)
}
