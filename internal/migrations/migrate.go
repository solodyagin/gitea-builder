package migrations

import (
	"embed"
	"errors"
	"fmt"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"gorm.io/gorm"
)

//go:embed sqlite/*.sql postgres/*.sql
var files embed.FS

// Up применяет встроенные миграции выбранной СУБД, допуская отсутствие новых миграций.
func Up(db *gorm.DB, driver string) error {
	source, operationErr := iofs.New(files, driver)
	if operationErr != nil {
		return operationErr
	}
	sqlDB, operationErr := db.DB()
	if operationErr != nil {
		return operationErr
	}
	var migrator *migrate.Migrate
	switch driver {
	case "sqlite":
		databaseDriver, operationErr := sqlite.WithInstance(sqlDB, &sqlite.Config{})
		if operationErr != nil {
			return operationErr
		}
		migrator, operationErr = migrate.NewWithInstance("iofs", source, "sqlite", databaseDriver)
		if operationErr != nil {
			return operationErr
		}
	case "postgres":
		databaseDriver, operationErr := postgres.WithInstance(sqlDB, &postgres.Config{})
		if operationErr != nil {
			return operationErr
		}
		migrator, operationErr = migrate.NewWithInstance("iofs", source, "postgres", databaseDriver)
		if operationErr != nil {
			return operationErr
		}
	default:
		return fmt.Errorf("unsupported driver %s", driver)
	}
	operationErr = migrator.Up()
	if errors.Is(operationErr, migrate.ErrNoChange) {
		return nil
	}
	return operationErr
}
