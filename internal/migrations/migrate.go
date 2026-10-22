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

func Up(db *gorm.DB, driver string) error {
	src, e := iofs.New(files, driver)
	if e != nil {
		return e
	}
	sql, e := db.DB()
	if e != nil {
		return e
	}
	var m *migrate.Migrate
	switch driver {
	case "sqlite":
		d, e := sqlite.WithInstance(sql, &sqlite.Config{})
		if e != nil {
			return e
		}
		m, e = migrate.NewWithInstance("iofs", src, "sqlite", d)
		if e != nil {
			return e
		}
	case "postgres":
		d, e := postgres.WithInstance(sql, &postgres.Config{})
		if e != nil {
			return e
		}
		m, e = migrate.NewWithInstance("iofs", src, "postgres", d)
		if e != nil {
			return e
		}
	default:
		return fmt.Errorf("unsupported driver %s", driver)
	}
	e = m.Up()
	if errors.Is(e, migrate.ErrNoChange) {
		return nil
	}
	return e
}
