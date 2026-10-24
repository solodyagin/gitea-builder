package migrations

import (
	"path/filepath"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"gitea-builder/internal/storage"
)

func TestActionAuditUpgradeAndRollbackPreserveHistory(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	source, err := iofs.New(files, "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	driver, err := sqlite.WithInstance(sqlDB, &sqlite.Config{})
	if err != nil {
		t.Fatal(err)
	}
	migrator, err := migrate.NewWithInstance("iofs", source, "sqlite", driver)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrator.Migrate(11); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO users(username,password_hash,role) VALUES ('existing','keep-hash','admin')").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO auth_events(username,event,outcome,auth_method,ip,request_id,created_at) VALUES ('existing','auth.login','success','password','192.0.2.1','prior-auth',CURRENT_TIMESTAMP)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO projects(name,repo_url,webhook_secret) VALUES ('existing','https://example.org/repo','keep-secret')").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO audit_events(user_id,username,actor_type,action,resource_type,resource_id,project_id,fields,outcome,status_code,ip,request_id,created_at) VALUES (1,'existing','user','project.update','project',1,1,'[]','success',200,'192.0.2.1','audit-test',CURRENT_TIMESTAMP)").Error; err != nil {
		t.Fatal(err)
	}
	var record storage.AuditEvent
	if err := db.First(&record).Error; err != nil || record.Username != "existing" {
		t.Fatal(record, err)
	}
	if err := db.Exec("DELETE FROM projects WHERE id=1").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DELETE FROM users WHERE id=1").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&record).Error; err != nil || record.Username != "existing" || record.ProjectID == nil {
		t.Fatal("audit snapshot lost after deletion", err)
	}
	// Старые данные проверяются независимо от удалённого объекта аудита.
	if err := db.Exec("INSERT INTO users(username,password_hash,role) VALUES ('retained','keep-hash','admin')").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrator.Steps(-1); err != nil {
		t.Fatal(err)
	}
	var user storage.User
	if err := db.First(&user).Error; err != nil || user.PasswordHash != "keep-hash" {
		t.Fatal(user, err)
	}
	var count int64
	if err := db.Model(&storage.AuthEvent{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatal("old authentication history lost", err)
	}
	if db.Migrator().HasTable(&storage.AuditEvent{}) {
		t.Fatal("rollback left audit table")
	}
	if err := migrator.Steps(1); err != nil {
		t.Fatal(err)
	}
}
