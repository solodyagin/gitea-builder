package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"gitea-builder/internal/storage"
)

func permissionUser(t *testing.T, a *API, u storage.User) (storage.User, string) {
	t.Helper()
	if err := a.DB.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	tok, err := a.Auth.Issue(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return u, tok.Access
}

func TestUserAdministration(t *testing.T) {
	a, h, _, admin := fixture(t)
	_, viewer := permissionUser(t, a, storage.User{Username: "reader", Role: "viewer"})
	for _, method := range []string{"GET", "POST", "PATCH"} {
		path := "/api/users"
		if method == "PATCH" {
			path += "/1"
		}
		if w := req(h, method, path, viewer, `{"role":"admin"}`); w.Code != 403 {
			t.Fatalf("non-admin %s: %d", method, w.Code)
		}
	}
	body := `{"username":"creator","password":"test-password-123","role":"developer"}`
	w := req(h, "POST", "/api/users", admin, body)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "password") {
		t.Fatal("password leak")
	}
	var u storage.User
	json.Unmarshal(w.Body.Bytes(), &u)
	if u.Role != "developer" {
		t.Fatal("permissions not saved")
	}
	if req(h, "POST", "/api/users", admin, body).Code != 409 {
		t.Fatal("duplicate accepted")
	}
	if req(h, "POST", "/api/users", admin, `{"username":"bad","password":"short"}`).Code != 400 {
		t.Fatal("weak password")
	}
	if req(h, "PATCH", "/api/users/1", admin, `{"role":"viewer"}`).Code != 409 {
		t.Fatal("last admin demoted")
	}
	old, _ := a.Auth.Issue(u.ID)
	w = req(h, "PATCH", fmt.Sprintf("/api/users/%d", u.ID), admin, `{"role":"admin"}`)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if req(h, "GET", "/api/me", old.Access, "").Code != 401 {
		t.Fatal("changed user session remains valid")
	}
	login := req(h, "POST", "/api/auth/login", "", `{"username":"creator","password":"test-password-123"}`)
	var tokens struct {
		Access string `json:"access_token"`
	}
	json.Unmarshal(login.Body.Bytes(), &tokens)
	if req(h, "GET", "/api/users", tokens.Access, "").Code != 200 {
		t.Fatal("promoted admin cannot manage users")
	}
	if req(h, "PATCH", "/api/users/1", tokens.Access, `{"role":"viewer"}`).Code != 200 {
		t.Fatal("cannot demote old admin after promotion")
	}
	if req(h, "GET", "/api/users", admin, "").Code != 401 {
		t.Fatal("old admin session not revoked")
	}
}

func TestPersonalProjectIsolation(t *testing.T) {
	a, h, shared, admin := fixture(t)
	owner, token := permissionUser(t, a, storage.User{Username: "owner", Role: "developer"})
	_, other := permissionUser(t, a, storage.User{Username: "other", Role: "developer"})
	w := req(h, "POST", "/api/projects", token, `{"name":"private","repo_url":"https://example.org/p.git","webhook_secret":"1234567890123456","owner_id":null}`)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var p storage.Project
	json.Unmarshal(w.Body.Bytes(), &p)
	if p.OwnerID == nil || *p.OwnerID != owner.ID {
		t.Fatal("owner spoofed")
	}
	for _, forged := range []string{fmt.Sprintf(`{"ID":%d,"name":"hijacked"}`, shared.ID), `{"OWNER_ID":null}`} {
		if req(h, "PATCH", fmt.Sprintf("/api/projects/%d", p.ID), token, forged).Code != 400 {
			t.Fatal("case insensitive field bypass")
		}
	}
	w = req(h, "PATCH", fmt.Sprintf("/api/projects/%d", p.ID), token, `{"owner_id":null,"name":"private-renamed"}`)
	json.Unmarshal(w.Body.Bytes(), &p)
	if w.Code != 200 || p.OwnerID == nil {
		t.Fatal("ownership changed")
	}
	for _, pid := range []uint{p.ID, shared.ID} {
		if req(h, "PATCH", fmt.Sprintf("/api/projects/%d", pid), other, `{"name":"stolen"}`).Code != 403 {
			t.Fatal("project edit bypass")
		}
		if req(h, "DELETE", fmt.Sprintf("/api/projects/%d", pid), other, "").Code != 403 {
			t.Fatal("project delete bypass")
		}
	}
	w = req(h, "POST", "/api/builds", token, fmt.Sprintf(`{"project_id":%d}`, p.ID))
	if w.Code != 202 {
		t.Fatal(w.Body.String())
	}
	var result struct {
		ID uint `json:"build_id"`
	}
	json.Unmarshal(w.Body.Bytes(), &result)
	var step storage.Step
	a.DB.Where("build_id = ?", result.ID).First(&step)
	for _, path := range []string{fmt.Sprintf("/api/builds/%d", result.ID), fmt.Sprintf("/api/builds/%d/steps/%d/logs", result.ID, step.ID), fmt.Sprintf("/api/builds/%d/steps/%d/logs/stream", result.ID, step.ID), fmt.Sprintf("/api/builds/%d/steps/%d/logs?download=1", result.ID, step.ID)} {
		if w := req(h, "GET", path, other, ""); w.Code != 404 {
			t.Fatalf("private read %s: %d", path, w.Code)
		}
	}
	for _, path := range []string{"/api/projects", "/api/builds", "/api/queue"} {
		w := req(h, "GET", path, other, "")
		if w.Code != 200 || strings.Contains(w.Body.String(), "private-renamed") {
			t.Fatal("private list leak", path, w.Body.String())
		}
	}
	for _, action := range []string{"cancel", "retry"} {
		if req(h, "POST", fmt.Sprintf("/api/builds/%d/%s", result.ID, action), other, "").Code != 404 {
			t.Fatal("private action bypass")
		}
	}
	if req(h, "POST", "/api/builds", other, fmt.Sprintf(`{"project_id":%d}`, p.ID)).Code != 403 {
		t.Fatal("private launch bypass")
	}
	if req(h, "GET", fmt.Sprintf("/api/builds/%d", result.ID), admin, "").Code != 200 {
		t.Fatal("admin cannot read private")
	}
	if req(h, "POST", fmt.Sprintf("/api/builds/%d/cancel", result.ID), token, "").Code != 202 {
		t.Fatal("owner cannot cancel")
	}
	if req(h, "POST", "/api/builds", token, fmt.Sprintf(`{"project_id":%d}`, shared.ID)).Code != 202 {
		t.Fatal("developer cannot launch shared")
	}
}

func TestRoleCancellationPermissions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		allowed bool
	}{{"viewer", false}, {"developer", true}, {"admin", true}} {
		t.Run(tc.name, func(t *testing.T) {
			a, h, p, _ := fixture(t)
			_, token := permissionUser(t, a, storage.User{Username: "cancel-" + tc.name, Role: tc.name})
			for _, status := range []string{"pending", "running"} {
				b := storage.Build{ProjectID: p.ID, Status: status, Priority: "normal"}
				if err := a.DB.Create(&b).Error; err != nil {
					t.Fatal(err)
				}
				allowed := tc.allowed
				expected := 403
				if allowed {
					expected = 202
				}
				w := req(h, "POST", fmt.Sprintf("/api/builds/%d/cancel", b.ID), token, "")
				if w.Code != expected {
					t.Fatalf("%s: got %d want %d: %s", status, w.Code, expected, w.Body.String())
				}
				if !allowed {
					var after storage.Build
					a.DB.First(&after, b.ID)
					if after.Status != status {
						t.Fatal("forbidden mutation")
					}
				}
			}
		})
	}
}

func TestQueueClearOnlyAuthorizedPendingProjects(t *testing.T) {
	a, h, shared, _ := fixture(t)
	owner, token := permissionUser(t, a, storage.User{Username: "owner", Role: "viewer"})
	other, _ := permissionUser(t, a, storage.User{Username: "other", Role: "viewer"})
	own := storage.Project{Name: "own", RepoURL: "https://example.org/a", OwnerID: &owner.ID}
	private := storage.Project{Name: "other-private", RepoURL: "https://example.org/b", OwnerID: &other.ID}
	a.DB.Create(&own)
	a.DB.Create(&private)
	for _, p := range []storage.Project{own, private, shared} {
		b := storage.Build{ProjectID: p.ID, Priority: "normal", Status: "pending"}
		a.DB.Create(&b)
	}
	w := req(h, "DELETE", "/api/queue", token, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"cancelled":1`) {
		t.Fatal(w.Code, w.Body.String())
	}
	var count int64
	a.DB.Model(&storage.Build{}).Where("status = ?", "pending").Count(&count)
	if count != 2 {
		t.Fatal("cancelled unauthorized tasks")
	}
	// Simulate a task starting between an HTTP read and cancellation.
	var b storage.Build
	a.DB.Where("project_id = ?", shared.ID).First(&b)
	a.DB.Model(&b).Update("status", "running")
	if err := a.Queue.CancelWithPolicy(b.ID, "pending-only", true, false); err == nil {
		t.Fatal("pending permission stopped running build")
	}
}

func TestRemovedPermissionsAreRejected(t *testing.T) {
	a, h, _, admin := fixture(t)
	user, _ := permissionUser(t, a, storage.User{Username: "partial", Role: "developer"})
	for _, field := range []string{"can_create_projects", "can_stop_shared_builds", "can_cancel_shared_tasks", "CAN_CREATE_PROJECTS"} {
		for _, method := range []string{"POST", "PATCH"} {
			path := "/api/users"
			if method == "PATCH" {
				path = fmt.Sprintf("/api/users/%d", user.ID)
			}
			response := req(h, method, path, admin, fmt.Sprintf(`{"%s":false}`, field))
			if response.Code != 400 {
				t.Fatal(response.Code, response.Body.String())
			}
		}
	}
	response := req(h, "GET", "/api/users", admin, "")
	if response.Code != 200 || strings.Contains(response.Body.String(), "can_create_projects") || strings.Contains(response.Body.String(), "can_stop_shared_builds") || strings.Contains(response.Body.String(), "can_cancel_shared_tasks") {
		t.Fatal(response.Body.String())
	}
	if response := req(h, "PATCH", fmt.Sprintf("/api/users/%d", user.ID), admin, `{"role":"operator"}`); response.Code != 400 {
		t.Fatal("operator accepted")
	}
	if response := req(h, "PATCH", fmt.Sprintf("/api/users/%d", user.ID), admin, `{"username":"renamed"}`); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	a.DB.First(&user, user.ID)
	if user.Role != "developer" {
		t.Fatal("unspecified role changed")
	}
}
