package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"gitea-builder/internal/auth"
	"gitea-builder/internal/builder"
	"gitea-builder/internal/config"
	"gitea-builder/internal/queue"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func fixture(t *testing.T) (*API, http.Handler, storage.Project, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db := testutil.DB(t)
	p := testutil.Project(t, db)
	c := new(config.Config)
	c.SecretKey = bytes.Repeat([]byte{1}, 32)
	c.Server.JWTSecret = strings.Repeat("j", 32)
	c.Server.AccessTTL = time.Minute
	c.Server.RefreshTTL = time.Hour
	p.WebhookSecret, _ = storage.Encrypt(c.SecretKey, "webhook-secret-long")
	db.Save(&p)
	q := queue.New(db, nil, 1, time.Minute, "replace")
	a := New(db, c, q, func(context.Context) error { return nil })
	u := storage.User{Username: "admin", Role: "admin", PasswordHash: "fixture-admin-hash"}
	db.Create(&u)
	tok, e := a.Auth.Issue(u.ID)
	if e != nil {
		t.Fatal(e)
	}
	return a, a.Router(nil), p, tok.Access
}

func req(h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestWebhookIdempotencyAndSignature(t *testing.T) {
	a, h, p, _ := fixture(t)
	send := func(sha, branch, signature string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"ref":"refs/heads/%s","after":"%s","head_commit":{"message":"test","author":{"name":"User"}}}`, branch, sha)
		r := httptest.NewRequest("POST", fmt.Sprintf("/api/webhook/%d", p.ID), strings.NewReader(body))
		r.Header.Set("X-Gitea-Event", "push")
		mac := hmac.New(sha256.New, []byte("webhook-secret-long"))
		mac.Write([]byte(body))
		sig := hex.EncodeToString(mac.Sum(nil))
		if signature != "" {
			sig = signature
		}
		r.Header.Set("X-Gitea-Signature", sig)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	sha := strings.Repeat("a", 40)
	if w := send(sha, "main", "bad"); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := send(sha, "other", ""); w.Code != 204 {
		t.Fatal(w.Code)
	}
	start := time.Now()
	if w := send(sha, "main", ""); w.Code != 202 {
		t.Fatal(w.Body.String())
	}
	t.Log("webhook latency", time.Since(start))
	if w := send(sha, "main", ""); w.Code != 202 || !strings.Contains(w.Body.String(), `"duplicate":true`) {
		t.Fatal(w.Body.String())
	}
	send(strings.Repeat("b", 40), "main", "")
	var bs []storage.Build
	a.DB.Order("id").Find(&bs)
	if len(bs) != 2 || bs[0].Status != "cancelled" || bs[1].Status != "pending" {
		t.Fatal(bs)
	}
	metrics := req(h, "GET", "/metrics", "", "")
	for _, expected := range []string{
		`webhook_requests_total{result="accepted"} 2`,
		`webhook_requests_total{result="duplicate"} 1`,
		`webhook_requests_total{result="ignored"} 1`,
		`webhook_requests_total{result="rejected"} 1`,
	} {
		if !strings.Contains(metrics.Body.String(), expected+"\n") {
			t.Errorf("missing webhook metric %q", expected)
		}
	}
}

func TestRolesFiltersAndLogs(t *testing.T) {
	a, h, p, token := fixture(t)
	if req(h, "GET", "/api/builds", "", "").Code != 401 {
		t.Fatal("unprotected API")
	}
	v := storage.User{Username: "viewer", Role: "viewer"}
	a.DB.Create(&v)
	vt, _ := a.Auth.Issue(v.ID)
	if req(h, "POST", "/api/projects", vt.Access, `{}`).Code != 403 {
		t.Fatal("role bypass")
	}
	for i := 0; i < 23; i++ {
		a.Queue.Enqueue(storage.Build{ProjectID: p.ID, CommitSHA: fmt.Sprint(i), Ref: "main", Priority: "normal"}, false)
	}
	w := req(h, "GET", "/api/builds", token, "")
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var result struct {
		Items  []storage.Build `json:"items"`
		Cursor string          `json:"next_cursor"`
	}
	json.Unmarshal(w.Body.Bytes(), &result)
	if len(result.Items) != 20 || result.Cursor == "" {
		t.Fatal("pagination")
	}
	w = req(h, "GET", "/api/builds?cursor="+result.Cursor, token, "")
	json.Unmarshal(w.Body.Bytes(), &result)
	if len(result.Items) != 3 {
		t.Fatal("second page")
	}
	if req(h, "GET", "/api/builds?from=invalid", token, "").Code != 400 {
		t.Fatal("invalid date")
	}
	var s storage.Step
	a.DB.Order("id").First(&s)
	log, e := builder.NewLog(a.DB, t.TempDir(), s)
	if e != nil {
		t.Fatal(e)
	}
	log.Line("stdout", "hello")
	log.Close()
	a.DB.Model(&s).Update("status", "success")
	path := fmt.Sprintf("/api/builds/%d/steps/%d/logs", s.BuildID, s.ID)
	w = req(h, "GET", path, token, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "hello") {
		t.Fatal(w.Body.String())
	}
	w = req(h, "GET", path+"/stream?token="+token, "", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "event: done") {
		t.Fatal(w.Body.String())
	}
	bad := fmt.Sprintf("/api/builds/999/steps/%d/logs", s.ID)
	if req(h, "GET", bad, token, "").Code != 404 {
		t.Fatal("step belongs to another build")
	}
}

func TestRefreshRotationLogout(t *testing.T) {
	a, h, _, token := fixture(t)
	cl, e := a.Auth.Parse(token, "access")
	if e != nil {
		t.Fatal(e)
	}
	toks, _ := a.Auth.Issue(cl.UserID)
	refresh := func(cookieName string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/auth/refresh", nil)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: toks.Refresh})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	response := refresh("gb_refresh")
	if response.Code != 200 {
		t.Fatal("refresh failed")
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "gb_refresh" || cookies[0].Value == "" || cookies[0].Value == toks.Refresh {
		t.Fatal("missing rotated refresh cookie")
	}
	if cookies[0].Path != "/api/auth" || !cookies[0].HttpOnly || cookies[0].Secure != a.Config.Server.SecureCookie || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].MaxAge != int(a.Config.Server.RefreshTTL/time.Second) {
		t.Fatal("unexpected refresh cookie attributes")
	}
	if refresh("gb_refresh").Code != 401 {
		t.Fatal("replayed refresh")
	}
	if _, e = a.Auth.Parse(toks.Access, "access"); e == nil {
		t.Fatal("old access valid")
	}
	response = req(h, "POST", "/api/auth/logout", token, "")
	if response.Code != 204 {
		t.Fatal("logout")
	}
	cookies = response.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "gb_refresh" || cookies[0].Value != "" || cookies[0].MaxAge != -1 || cookies[0].Path != "/api/auth" {
		t.Fatal("refresh cookie not deleted")
	}
	if req(h, "GET", "/api/me", token, "").Code != 401 {
		t.Fatal("logout ineffective")
	}
	_ = auth.Random()
}

func TestProjectSecretsAndLoginLimit(t *testing.T) {
	_, h, _, token := fixture(t)
	body := `{"name":"other","repo_url":"https://example.com/repo.git","webhook_secret":"secret-at-least-16"}`
	w := req(h, "POST", "/api/projects", token, body)
	if w.Code != 200 || strings.Contains(w.Body.String(), "secret-at-least-16") {
		t.Fatal(w.Body.String())
	}
	for i := 0; i < 5; i++ {
		if req(h, "POST", "/api/auth/login", "", `{"username":"no","password":"bad"}`).Code != 401 {
			t.Fatal("unexpected login")
		}
	}
	if req(h, "POST", "/api/auth/login", "", `{}`).Code != 429 {
		t.Fatal("rate limit missing")
	}
}

func TestSSEReconnectFromEveryLine(t *testing.T) {
	a, h, p, token := fixture(t)
	b, _, e := a.Queue.Enqueue(storage.Build{ProjectID: p.ID, CommitSHA: "stream", Ref: "main", Priority: "normal"}, false)
	if e != nil {
		t.Fatal(e)
	}
	var step storage.Step
	a.DB.Where("build_id = ?", b.ID).First(&step)
	log, e := builder.NewLog(a.DB, t.TempDir(), step)
	if e != nil {
		t.Fatal(e)
	}
	log.Line("stdout", "first line")
	log.Line("stderr", "second line")
	if e = log.Close(); e != nil {
		t.Fatal(e)
	}
	a.DB.Model(&step).Update("status", "success")
	a.DB.First(&step, step.ID)
	lines, _, e := readLines(step.LogFilePath, 0, 10)
	if e != nil || len(lines) != 2 || lines[0].Cursor <= 0 || lines[1].Cursor <= lines[0].Cursor {
		t.Fatal("invalid cursors", lines, e)
	}
	endpoint := fmt.Sprintf("/api/builds/%d/steps/%d/logs/stream?token=%s", b.ID, step.ID, token)
	w := req(h, "GET", endpoint, "", "")
	if strings.Count(w.Body.String(), "id: ") != 2 {
		t.Fatal("each SSE line needs its own cursor", w.Body.String())
	}
	r := httptest.NewRequest("GET", endpoint, nil)
	r.Header.Set("Last-Event-ID", fmt.Sprint(lines[0].Cursor))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if strings.Contains(w.Body.String(), "first line") || !strings.Contains(w.Body.String(), "second line") || !strings.Contains(w.Body.String(), "event: done") {
		t.Fatal(w.Body.String())
	}
}
