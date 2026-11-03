package migrations

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	sqlite "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

func checkBuiltinRolesMigration(t *testing.T, db *gorm.DB, migrator *migrate.Migrate) {
	t.Helper()
	if err := migrator.Migrate(17); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"viewer", "operator", "admin"} {
		for flags := 0; flags < 8; flags++ {
			username := fmt.Sprintf("%s-%d", role, flags)
			if err := db.Exec("INSERT INTO users(username,password_hash,role,can_create_projects,can_stop_shared_builds,can_cancel_shared_tasks,zitadel_issuer,zitadel_subject) VALUES (?,?,?,?,?,?,?,?)", username, "keep-hash", role, flags&1 != 0, flags&2 != 0, flags&4 != 0, "https://identity.example", username).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	var owner storage.User
	if err := db.Select("id").Where("username = ?", "viewer-1").First(&owner).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO projects(name,repo_url,webhook_secret,owner_id) VALUES ('personal','https://example.org/repo','keep-secret',?)", owner.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO sessions(id,user_id,revoked) VALUES ('old-session',?,FALSE)", owner.ID).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrator.Steps(1); err != nil {
			t.Fatal(err)
		}
		for _, role := range []string{"viewer", "operator", "admin"} {
			for flags := 0; flags < 8; flags++ {
				username := fmt.Sprintf("%s-%d", role, flags)
				var user storage.User
				if err := db.Where("username = ?", username).First(&user).Error; err != nil {
					t.Fatal(err)
				}
				expected := role
				if role == "operator" || (role == "viewer" && flags != 0) {
					expected = "developer"
				}
				if user.Role != expected || user.PasswordHash != "keep-hash" || user.ZitadelSubject != username {
					t.Fatal(user)
				}
			}
		}
		for _, column := range []string{"can_create_projects", "can_stop_shared_builds", "can_cancel_shared_tasks"} {
			if db.Migrator().HasColumn("users", column) {
				t.Fatal("column remains", column)
			}
		}
		var session storage.Session
		if err := db.First(&session, "id = ?", "old-session").Error; err != nil || !session.Revoked {
			t.Fatal(session, err)
		}
		var project storage.Project
		if err := db.First(&project, "name = ?", "personal").Error; err != nil || project.OwnerID == nil || *project.OwnerID != owner.ID || project.WebhookSecret != "keep-secret" {
			t.Fatal(project, err)
		}
		if err := migrator.Steps(-1); err != nil {
			t.Fatal(err)
		}
		var previous struct {
			Role              string
			CanCreateProjects bool
		}
		if err := db.Table("users").Where("id = ?", owner.ID).First(&previous).Error; err != nil || previous.Role != "operator" || !previous.CanCreateProjects {
			t.Fatal(previous, err)
		}
		// Restore pre-upgrade role/flags so the second cycle checks the same inputs.
		for _, role := range []string{"viewer", "operator", "admin"} {
			for flags := 0; flags < 8; flags++ {
				if err := db.Exec("UPDATE users SET role=?,can_create_projects=?,can_stop_shared_builds=?,can_cancel_shared_tasks=? WHERE username=?", role, flags&1 != 0, flags&2 != 0, flags&4 != 0, fmt.Sprintf("%s-%d", role, flags)).Error; err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func TestBuiltinRolesUpgradeDown(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "roles.db"))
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
	checkBuiltinRolesMigration(t, db, migrator)
}
