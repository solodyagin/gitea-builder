package auth

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func TestProjectRolesStrictParsing(t *testing.T) {
	for _, test := range []struct {
		raw     string
		roles   []string
		invalid bool
	}{
		{`{"viewer":{"org":"example"},"empty":{}}`, []string{"viewer"}, false},
		{`[{"viewer":{"org":"example"}},{"admin":{"other":"example"}}]`, []string{"admin", "viewer"}, false},
		{`null`, nil, false},
		{`{}`, []string{}, false},
		{`["admin"]`, nil, true},
		{`{"admin":true}`, nil, true},
		{`{"admin":{"org":123}}`, nil, true},
		{`{"admin":{"":"domain"}}`, nil, true},
		{`{"admin":{"org":null}}`, nil, true},
		{`{"admin":null,"viewer":{"org":"example"}}`, nil, true},
		{`[null,{"admin":{"org":"example"}}]`, nil, true},
	} {
		roles, err := projectRoles(json.RawMessage(test.raw))
		if (err != nil) != test.invalid || !test.invalid && !reflect.DeepEqual(roles, test.roles) {
			t.Fatal(test.raw, roles, err)
		}
	}
}

func TestDeviceFlowCarriesOnlyVerifiedCurrentProjectRoles(t *testing.T) {
	for _, roles := range []any{map[string]any{"admin": map[string]string{"org": "example"}}, []any{map[string]any{"admin": map[string]string{"org": "example"}}}, map[string]any{"admin": true}, nil} {
		provider := testutil.OIDC(t)
		provider.Roles = roles
		provider.ExpectedScope = "openid profile urn:zitadel:iam:org:project:role:viewer urn:zitadel:iam:org:project:role:developer urn:zitadel:iam:org:project:role:admin"
		flow := NewDeviceFlow(config.Zitadel{Enabled: true, Issuer: provider.URL, ClientID: "device-client"})
		now := time.Now()
		flow.now = func() time.Time { return now }
		authorization, err := flow.Start(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		now = now.Add(5 * time.Second)
		result, err := flow.Poll(context.Background(), authorization.FlowID)
		if err != nil || result.Username != provider.Username {
			t.Fatal(result, err)
		}
		_, malformed := roles.(map[string]any)
		if roles == nil || malformed && reflect.DeepEqual(roles.(map[string]any)["admin"], true) {
			if len(result.Roles) > 0 {
				t.Fatal("invalid roles granted access", result.Roles)
			}
		} else if !reflect.DeepEqual(result.Roles, []string{"admin"}) {
			t.Fatal(result.Roles)
		}
	}
}

func TestPrepareIdentitiesPreservesLocalAdminAndNormalizesOnce(t *testing.T) {
	db := testutil.DB(t)
	external := storage.User{Username: "external", Role: "admin", PasswordHash: "old-hash", ZitadelIssuer: "https://identity.example", ZitadelSubject: "subject"}
	if err := db.Create(&external).Error; err != nil {
		t.Fatal(err)
	}
	service := Service{DB: db, Config: &config.Config{}}
	if err := service.PrepareIdentities(); err == nil {
		t.Fatal("upgrade without local admin allowed")
	}
	var unchanged storage.User
	db.First(&unchanged, external.ID)
	if unchanged.PasswordHash != "old-hash" {
		t.Fatal("failed upgrade removed password")
	}
	local := storage.User{Username: "local-admin", Role: "admin", PasswordHash: "local-hash"}
	if err := db.Create(&local).Error; err != nil {
		t.Fatal(err)
	}
	old := storage.Session{ID: "old-session", UserID: external.ID, ExpiresAt: time.Now().Add(time.Hour)}
	if err := db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	if err := service.PrepareIdentities(); err != nil {
		t.Fatal(err)
	}
	var normalized storage.User
	db.First(&normalized, external.ID)
	if normalized.PasswordHash != "" {
		t.Fatal("external password retained")
	}
	var session storage.Session
	db.First(&session, "id = ?", old.ID)
	if !session.Revoked {
		t.Fatal("legacy session retained")
	}
	fresh := storage.Session{ID: "new-session", UserID: external.ID, ExpiresAt: time.Now().Add(time.Hour)}
	db.Create(&fresh)
	if err := service.PrepareIdentities(); err != nil {
		t.Fatal(err)
	}
	db.First(&fresh, "id = ?", fresh.ID)
	if fresh.Revoked {
		t.Fatal("restart revoked a new session")
	}
	var savedLocal storage.User
	db.First(&savedLocal, local.ID)
	if savedLocal.PasswordHash != "local-hash" {
		t.Fatal("local password changed")
	}
}

func TestLocalAdministratorPreflightSupportsOldSchemas(t *testing.T) {
	db, err := storage.Open("sqlite", filepath.Join(t.TempDir(), "preflight.db"))
	if err != nil {
		t.Fatal(err)
	}
	connection, _ := db.DB()
	defer connection.Close()
	if err := CheckLocalAdministrator(db); err != nil {
		t.Fatal("fresh database rejected", err)
	}
	if err := db.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT, role TEXT, password_hash TEXT)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO users (username,role,password_hash) VALUES ('admin','admin','keep-hash')").Error; err != nil {
		t.Fatal(err)
	}
	if err := CheckLocalAdministrator(db); err != nil {
		t.Fatal("pre-Zitadel database rejected", err)
	}
	if err := db.Exec("ALTER TABLE users ADD COLUMN zitadel_subject TEXT NOT NULL DEFAULT ''").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE users SET zitadel_subject = 'subject'").Error; err != nil {
		t.Fatal(err)
	}
	if err := CheckLocalAdministrator(db); err == nil {
		t.Fatal("external-only database accepted")
	}
	if db.Migrator().HasTable(&storage.DisabledZitadelIdentity{}) {
		t.Fatal("preflight mutated schema")
	}
	var user storage.User
	if err := db.First(&user).Error; err != nil || user.PasswordHash != "keep-hash" {
		t.Fatal("preflight mutated user", err)
	}
}
