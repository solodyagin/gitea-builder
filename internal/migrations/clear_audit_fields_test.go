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

func TestClearAuditFieldsUpgradeDown(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "clear-audit-fields.db"))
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
	checkClearAuditFieldsMigration(t, db, migrator)
}

func checkClearAuditFieldsMigration(t *testing.T, db *gorm.DB, migrator *migrate.Migrate) {
	t.Helper()
	if err := migrator.Migrate(20); err != nil {
		t.Fatal(err)
	}
	for _, fields := range []string{`["name","git_token"]`, `[]`, `["role"]`} {
		if err := db.Exec(`INSERT INTO audit_events(user_id,username,actor_type,action,resource_type,resource_id,project_id,build_id,environment,fields,affected_count,duplicate,outcome,status_code,ip,request_id,created_at) VALUES(1,'existing','user','project.update','project',2,2,3,'staging',?,4,true,'success',200,'192.0.2.1','retained-request',CURRENT_TIMESTAMP)`, fields).Error; err != nil {
			t.Fatal(err)
		}
	}
	var expected []storage.AuditEvent
	if err := db.Order("id").Find(&expected).Error; err != nil {
		t.Fatal(err)
	}
	checkHistory := func() {
		t.Helper()
		var actual []storage.AuditEvent
		if err := db.Order("id").Find(&actual).Error; err != nil {
			t.Fatal(err)
		}
		var fieldValues []string
		if err := db.Raw("SELECT fields FROM audit_events ORDER BY id").Scan(&fieldValues).Error; err != nil {
			t.Fatal(err)
		}
		for _, value := range fieldValues {
			if value != "[]" {
				t.Fatalf("old field names retained: %s", value)
			}
		}
		if !reflect.DeepEqual(actual, expected) {
			t.Fatalf("audit history changed beyond field names: got %+v, want %+v", actual, expected)
		}
	}
	for range 2 {
		if err := migrator.Steps(1); err != nil {
			t.Fatal(err)
		}
		checkHistory()
		if err := migrator.Steps(-1); err != nil {
			t.Fatal(err)
		}
		checkHistory()
	}
}
