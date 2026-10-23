package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"gitea-builder/internal/auth"
	"gitea-builder/internal/storage"
)

type authenticationRecord struct {
	Event     string `json:"event"`
	Outcome   string `json:"outcome"`
	Method    string `json:"auth_method"`
	Username  string `json:"username"`
	UserID    uint   `json:"user_id"`
	IP        string `json:"ip"`
	RequestID string `json:"request_id"`
	Level     string `json:"level"`
}

func captureAuthenticationLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &output
}

func authenticationRecords(t *testing.T, output *bytes.Buffer) []authenticationRecord {
	t.Helper()
	var records []authenticationRecord
	for _, line := range bytes.Split(bytes.TrimSpace(output.Bytes()), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var record authenticationRecord
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(record.Event, "auth.") {
			records = append(records, record)
		}
	}
	return records
}

func assertAuthenticationSecretsAbsent(t *testing.T, output *bytes.Buffer, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if secret != "" && strings.Contains(output.String(), secret) {
			t.Fatal("authentication log contains a secret")
		}
	}
}

func TestPasswordLoginLogging(t *testing.T) {
	const password = "test-password-123"
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, body, username string
		status               int
		issueFailure         bool
	}{
		{name: "success", body: `{"username":"admin","password":"test-password-123"}`, username: "admin", status: 200},
		{name: "wrong password", body: `{"username":"admin","password":"incorrect-secret"}`, username: "admin", status: 401},
		{name: "unknown user", body: `{"username":"unknown","password":"test-password-123"}`, username: "unknown", status: 401},
		{name: "malformed body", body: `{"password":"test-password-123"`, status: 400},
		{name: "session failure", body: `{"username":"admin","password":"test-password-123"}`, username: "admin", status: 500, issueFailure: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			serverAPI, handler, _, _ := fixture(t)
			if err := serverAPI.DB.Model(&storage.User{}).Where("username = ?", "admin").Update("password_hash", string(passwordHash)).Error; err != nil {
				t.Fatal(err)
			}
			if test.issueFailure {
				if err := serverAPI.DB.Callback().Create().Before("gorm:create").Register("test:reject_session", func(database *gorm.DB) {
					if database.Statement.Table == "sessions" {
						database.AddError(errors.New("session creation failed"))
					}
				}); err != nil {
					t.Fatal(err)
				}
			}
			output := captureAuthenticationLogs(t)
			response := req(handler, "POST", "/api/auth/login", "", test.body)
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d", response.Code, test.status)
			}
			records := authenticationRecords(t, output)
			if len(records) != 1 {
				t.Fatalf("got %d authentication events, want 1", len(records))
			}
			record := records[0]
			outcome, level := "failure", "WARN"
			if test.status == 200 {
				outcome, level = "success", "INFO"
			}
			if record.Event != "auth.login" || record.Outcome != outcome || record.Level != level || record.Method != "password" || record.Username != test.username {
				t.Fatalf("unexpected event: %+v", record)
			}
			if record.IP != "192.0.2.1" || record.RequestID == "" || record.RequestID != response.Header().Get("X-Request-ID") {
				t.Fatal("missing request metadata")
			}
			assertAuthenticationSecretsAbsent(t, output, password, "incorrect-secret", string(passwordHash), serverAPI.Config.Server.JWTSecret)
			if test.status != 200 {
				return
			}
			var tokens auth.Tokens
			if err := json.Unmarshal(response.Body.Bytes(), &tokens); err != nil {
				t.Fatal(err)
			}
			claims, err := serverAPI.Auth.Parse(tokens.Access, "access")
			if err != nil || record.UserID == 0 || record.UserID != claims.UserID {
				t.Fatal("incorrect authenticated user")
			}
			refreshCookie := response.Result().Cookies()[0]
			assertAuthenticationSecretsAbsent(t, output, tokens.Access, refreshCookie.Value, claims.SessionID)
			request := httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
			request.AddCookie(refreshCookie)
			refreshed := httptest.NewRecorder()
			handler.ServeHTTP(refreshed, request)
			if refreshed.Code != 200 || len(authenticationRecords(t, output)) != 1 {
				t.Fatal("refresh must not generate a login event")
			}
		})
	}
}

func TestLogoutLogging(t *testing.T) {
	for _, test := range []struct {
		name          string
		updateFailure bool
		unauthorized  bool
		status        int
	}{
		{name: "success", status: 204},
		{name: "revocation failure", updateFailure: true, status: 500},
		{name: "unauthorized", unauthorized: true, status: 401},
	} {
		t.Run(test.name, func(t *testing.T) {
			serverAPI, handler, _, token := fixture(t)
			if test.updateFailure {
				if err := serverAPI.DB.Callback().Update().Before("gorm:update").Register("test:reject_revocation", func(database *gorm.DB) {
					if database.Statement.Table == "sessions" {
						database.AddError(errors.New("session revocation failed"))
					}
				}); err != nil {
					t.Fatal(err)
				}
			}
			output := captureAuthenticationLogs(t)
			if test.unauthorized {
				token = "invalid-access-token"
			}
			response := req(handler, "POST", "/api/auth/logout", token, "")
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d", response.Code, test.status)
			}
			records := authenticationRecords(t, output)
			if test.unauthorized {
				if len(records) != 0 {
					t.Fatal("unauthenticated request generated a logout event")
				}
				return
			}
			if len(records) != 1 {
				t.Fatalf("got %d authentication events, want 1", len(records))
			}
			record := records[0]
			outcome, level := "success", "INFO"
			if test.updateFailure {
				outcome, level = "failure", "WARN"
			}
			if record.Event != "auth.logout" || record.Outcome != outcome || record.Level != level || record.Username != "admin" || record.UserID == 0 || record.Method != "" {
				t.Fatalf("unexpected event: %+v", record)
			}
			if record.IP != "192.0.2.1" || record.RequestID == "" || record.RequestID != response.Header().Get("X-Request-ID") {
				t.Fatal("missing request metadata")
			}
			assertAuthenticationSecretsAbsent(t, output, token)
			_, err := serverAPI.Auth.Parse(token, "access")
			if (err == nil) != test.updateFailure {
				t.Fatal("unexpected session revocation state")
			}
		})
	}
}
