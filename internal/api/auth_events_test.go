package api

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"gitea-builder/internal/auth"
	"gitea-builder/internal/storage"
)

func TestAuthEventsLifecycle(t *testing.T) {
	serverAPI, handler, _, adminToken := fixture(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("private-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := serverAPI.DB.Model(&storage.User{}).Where("username = ?", "admin").Update("password_hash", string(hash)).Error; err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"username":"unknown","password":"private-password"}`, `{"username":"admin","password":"incorrect-password"}`, `{`} {
		response := req(handler, "POST", "/api/auth/login", "", body)
		if response.Code != 401 && response.Code != 400 {
			t.Fatal(response.Code)
		}
	}
	response := req(handler, "POST", "/api/auth/login", "", `{"username":"admin","password":"private-password"}`)
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	var tokens auth.Tokens
	if err := json.Unmarshal(response.Body.Bytes(), &tokens); err != nil {
		t.Fatal(err)
	}
	if response := req(handler, "POST", "/api/auth/logout", tokens.Access, ""); response.Code != 204 {
		t.Fatal(response.Body.String())
	}
	// Повторный выход отклоняется и не создаёт ложного события выхода.
	req(handler, "POST", "/api/auth/logout", tokens.Access, "")
	response = req(handler, "GET", "/api/auth-events", adminToken, "")
	var result struct {
		Items []storage.AuthEvent `json:"items"`
	}
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 5 {
		t.Fatalf("got %d events", len(result.Items))
	}
	for index, record := range result.Items {
		if record.CreatedAt.IsZero() || record.IP != "192.0.2.1" || record.RequestID == "" {
			t.Fatalf("missing metadata: %+v", record)
		}
		if (record.Outcome == "success") != (index < 2) {
			t.Fatalf("unexpected outcome: %+v", record)
		}
	}
	if result.Items[0].Event != "auth.logout" || result.Items[1].UserID == nil || result.Items[4].Username != "unknown" {
		t.Fatal(result.Items)
	}
	for _, secret := range []string{"private-password", "incorrect-password", string(hash), tokens.Access} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatal("audit exposes secret")
		}
	}
	// Шестой запрос ограничен по IP, но также попадает в журнал.
	req(handler, "POST", "/api/auth/login", "", `{}`)
	if response := req(handler, "POST", "/api/auth/login", "", `{}`); response.Code != 429 {
		t.Fatal(response.Code)
	}
	var count int64
	serverAPI.DB.Model(&storage.AuthEvent{}).Count(&count)
	if count != 7 {
		t.Fatal(count)
	}
}

func TestAuthEventsAccessSearchAndPagination(t *testing.T) {
	serverAPI, handler, _, token := fixture(t)
	for _, role := range []string{"viewer", "developer"} {
		user := storage.User{Username: role, Role: role}
		if err := serverAPI.DB.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		tokens, err := serverAPI.Auth.Issue(user.ID)
		if err != nil {
			t.Fatal(err)
		}
		if response := req(handler, "GET", "/api/auth-events", tokens.Access, ""); response.Code != 403 {
			t.Fatal("role bypass", role, response.Code)
		}
	}
	if req(handler, "GET", "/api/auth-events", "", "").Code != 401 {
		t.Fatal("unauthenticated access")
	}
	timestamp := time.Date(2026, 10, 23, 10, 0, 0, 0, time.UTC)
	records := []storage.AuthEvent{
		{Username: "Alice", Event: "auth.login", Outcome: "success", AuthMethod: "password", IP: "192.0.2.5", RequestID: "request-a", CreatedAt: timestamp},
		{Username: "alice_100%", Event: "auth.login", Outcome: "failure", AuthMethod: "password", IP: "192.0.2.6", RequestID: "request-b", CreatedAt: timestamp},
		{Username: "Bob", Event: "auth.logout", Outcome: "success", IP: "192.0.2.7", RequestID: "request-c", CreatedAt: timestamp.Add(time.Hour)},
	}
	if err := serverAPI.DB.Create(&records).Error; err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		query string
		count int
	}{
		{"", 3},
		{"q=ALICE", 2},
		{"q=" + url.QueryEscape("_100%"), 1},
		{"q=192.0.2.7", 1},
		{"q=request-b", 1},
		{"q=" + url.QueryEscape("' OR 1=1 --"), 0},
		{"event=auth.login&outcome=failure", 1},
		{"from=2026-10-23T11:00:00Z&to=2026-10-23T11:00:00Z", 1},
		{"q=Alice&event=auth.logout", 0},
	} {
		response := req(handler, "GET", "/api/auth-events?"+test.query, token, "")
		var result struct {
			Items []storage.AuthEvent `json:"items"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if response.Code != 200 || len(result.Items) != test.count {
			t.Fatalf("%s: %d %s", test.query, response.Code, response.Body.String())
		}
	}
	response := req(handler, "GET", "/api/auth-events?limit=2", token, "")
	var page struct {
		Items  []storage.AuthEvent `json:"items"`
		Cursor string              `json:"next_cursor"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.Items[0].ID != records[2].ID || page.Cursor != fmt.Sprint(records[1].ID) {
		t.Fatal(page)
	}
	response = req(handler, "GET", "/api/auth-events?limit=2&cursor="+page.Cursor, token, "")
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != records[0].ID || page.Cursor != "" {
		t.Fatal(page)
	}
	for _, query := range []string{"event=invalid", "outcome=invalid", "from=invalid", "to=invalid", "from=2026-10-24T00:00:00Z&to=2026-10-23T00:00:00Z", "cursor=0", "cursor=-1", "cursor=bad", "q=" + strings.Repeat("a", 257)} {
		if response := req(handler, "GET", "/api/auth-events?"+query, token, ""); response.Code != 400 {
			t.Fatalf("%s: %d", query, response.Code)
		}
	}
}

func TestAuthEventsPersistenceFailureDoesNotPreventLogout(t *testing.T) {
	serverAPI, handler, _, token := fixture(t)
	if err := serverAPI.DB.Migrator().DropTable(&storage.AuthEvent{}); err != nil {
		t.Fatal(err)
	}
	response := req(handler, "POST", "/api/auth/logout", token, "")
	if response.Code != 204 {
		t.Fatal(response.Code, response.Body.String())
	}
	if _, err := serverAPI.Auth.Parse(token, "access"); err == nil {
		t.Fatal("audit failure prevented session revocation")
	}
}
