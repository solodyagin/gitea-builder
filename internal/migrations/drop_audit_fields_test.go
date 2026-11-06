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

func TestDropAuditFieldsUpgradeDown(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "drop-audit-fields.db"))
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
	checkDropAuditFieldsMigration(t, db, migrator)
}

func checkDropAuditFieldsMigration(t *testing.T, db *gorm.DB, migrator *migrate.Migrate) {
	t.Helper()
	if err := migrator.Migrate(21); err != nil {
		t.Fatal(err)
	}
	for _, fields := range []string{`["name","git_token"]`, `[]`, `["role"]`} {
		if err := db.Exec(`INSERT INTO audit_events(user_id,username,actor_type,action,resource_type,resource_id,project_id,build_id,environment,fields,affected_count,duplicate,outcome,status_code,ip,request_id,created_at) VALUES(1,'existing','user','project.update','project',2,2,3,'staging',?,4,true,'success',200,'192.0.2.1','retained-request',CURRENT_TIMESTAMP)`, fields).Error; err != nil {
			t.Fatal(err)
		}
	}
	// Читаем только колонки модели: PostgreSQL кеширует тип результата SELECT * между up/down.
	columns := "id,user_id,username,actor_type,action,resource_type,resource_id,project_id,build_id,environment,affected_count,duplicate,outcome,status_code,ip,request_id,created_at"
	var expected []storage.AuditEvent
	if err := db.Select(columns).Order("id").Find(&expected).Error; err != nil {
		t.Fatal(err)
	}
	checkHistory := func() {
		t.Helper()
		var actual []storage.AuditEvent
		if err := db.Select(columns).Order("id").Find(&actual).Error; err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(actual, expected) {
			t.Fatalf("audit history changed beyond field names: got %+v, want %+v", actual, expected)
		}
	}
	for range 2 {
		if err := migrator.Steps(1); err != nil {
			t.Fatal(err)
		}
		if db.Migrator().HasColumn("audit_events", "fields") {
			t.Fatal("request fields column still exists")
		}
		event := storage.AuditEvent{Username: "new", ActorType: "user", Action: "user.update", ResourceType: "user", Outcome: "success", StatusCode: 200}
		if err := db.Create(&event).Error; err != nil {
			t.Fatal("cannot write audit event after dropping column", err)
		}
		var saved storage.AuditEvent
		if err := db.Select(columns).First(&saved, event.ID).Error; err != nil {
			t.Fatal(err)
		}
		expected = append(expected, saved)
		checkHistory()
		if err := migrator.Steps(-1); err != nil {
			t.Fatal(err)
		}
		if !db.Migrator().HasColumn("audit_events", "fields") {
			t.Fatal("down migration did not restore column")
		}
		var fieldValues []string
		if err := db.Raw("SELECT fields FROM audit_events ORDER BY id").Scan(&fieldValues).Error; err != nil {
			t.Fatal(err)
		}
		for _, value := range fieldValues {
			if value != "[]" {
				t.Fatalf("down restored removed field names: %s", value)
			}
		}
		checkHistory()
	}
}
