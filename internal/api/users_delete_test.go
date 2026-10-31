package api

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"gitea-builder/internal/storage"
)

func TestDeleteUserValidation(t *testing.T) {
	api, handler, _, admin := fixture(t)
	user, token := permissionUser(t, api, storage.User{Username: "target", Role: "viewer"})
	path := fmt.Sprintf("/api/users/%d", user.ID)
	for _, test := range []struct {
		name, path, token, body string
		code                    int
	}{
		{"anonymous", path, "", "", 401},
		{"viewer", path, token, "", 403},
		{"self", "/api/users/1", admin, "", 403},
		{"invalid ID", "/api/users/no", admin, "", 400},
		{"zero ID", "/api/users/0", admin, "", 400},
		{"missing", "/api/users/99999", admin, "", 404},
		{"malformed", path, admin, "{", 400},
		{"unknown field", path, admin, `{"owner_id":1}`, 400},
		{"trailing JSON", path, admin, `{} {}`, 400},
		{"invalid owner type", path, admin, `{"transfer_owner_id":"1"}`, 400},
		{"zero owner", path, admin, `{"transfer_owner_id":0}`, 400},
		{"missing owner", path, admin, `{"transfer_owner_id":99999}`, 400},
		{"self owner", path, admin, fmt.Sprintf(`{"transfer_owner_id":%d}`, user.ID), 400},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := req(handler, "DELETE", test.path, test.token, test.body)
			if response.Code != test.code {
				t.Fatalf("status %d: %s", response.Code, response.Body.String())
			}
		})
	}
	if response := req(handler, "DELETE", path, admin, ""); response.Code != 204 {
		t.Fatal(response.Code, response.Body.String())
	}
	if response := req(handler, "DELETE", path, admin, ""); response.Code != 404 {
		t.Fatal(response.Code)
	}
	var audit storage.AuditEvent
	if err := api.DB.Where("action = ? AND outcome = ?", "user.delete", "success").First(&audit).Error; err != nil {
		t.Fatal(err)
	}
	if audit.ResourceID == nil || *audit.ResourceID != user.ID || len(audit.Fields) != 0 {
		t.Fatal(audit)
	}
}

func TestDeleteUserTransfersProjectsAndRevokesSessions(t *testing.T) {
	api, handler, shared, admin := fixture(t)
	user, oldAccess := permissionUser(t, api, storage.User{Username: "owner", Role: "admin", ZitadelIssuer: "https://identity.example", ZitadelSubject: "subject"})
	owner, ownerToken := permissionUser(t, api, storage.User{Username: "recipient", Role: "viewer"})
	tokens, err := api.Auth.Issue(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	projects := []storage.Project{
		{Name: "first", OwnerID: &user.ID, RepoURL: "https://example.com/repo.git", GitCredentials: "encrypted-credentials"},
		{Name: "second", OwnerID: &user.ID, WebhookSecret: "encrypted-secret"},
	}
	for index := range projects {
		if err := api.DB.Create(&projects[index]).Error; err != nil {
			t.Fatal(err)
		}
	}
	build := storage.Build{ProjectID: projects[0].ID, Status: "running", Priority: "normal", TriggeredBy: user.Username}
	if err := api.DB.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	event := storage.AuthEvent{UserID: &user.ID, Username: user.Username, Event: "auth.login", Outcome: "success", AuthMethod: "zitadel"}
	if err := api.DB.Create(&event).Error; err != nil {
		t.Fatal(err)
	}
	history := storage.AuditEvent{UserID: &user.ID, Username: user.Username, ActorType: "user", Action: "project.create", ResourceType: "project", Outcome: "success", StatusCode: 200}
	if err := api.DB.Create(&history).Error; err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/users/%d", user.ID)
	if response := req(handler, "DELETE", path, admin, ""); response.Code != 409 {
		t.Fatal(response.Code, response.Body.String())
	}
	if _, err := api.Auth.Parse(tokens.Refresh, "refresh"); err != nil {
		t.Fatal("rejected deletion revoked session", err)
	}
	if response := req(handler, "DELETE", path, admin, fmt.Sprintf(`{"transfer_owner_id":%d}`, owner.ID)); response.Code != 204 {
		t.Fatal(response.Code, response.Body.String())
	}
	for _, access := range []string{oldAccess, tokens.Access} {
		if response := req(handler, "GET", "/api/me", access, ""); response.Code != 401 {
			t.Fatal("access remains valid", response.Code)
		}
	}
	refreshRequest := httptest.NewRequest("POST", "/api/auth/refresh", nil)
	refreshRequest.Header.Set("Cookie", "gb_refresh="+tokens.Refresh)
	refreshResponse := httptest.NewRecorder()
	handler.ServeHTTP(refreshResponse, refreshRequest)
	if refreshResponse.Code != 401 {
		t.Fatal("refresh remains valid", refreshResponse.Code)
	}
	var sessions int64
	api.DB.Model(&storage.Session{}).Where("user_id = ?", user.ID).Count(&sessions)
	if sessions != 0 {
		t.Fatal("sessions remain")
	}
	for _, original := range projects {
		var project storage.Project
		if err := api.DB.First(&project, original.ID).Error; err != nil {
			t.Fatal(err)
		}
		if project.OwnerID == nil || *project.OwnerID != owner.ID || project.GitCredentials != original.GitCredentials || project.WebhookSecret != original.WebhookSecret {
			t.Fatal(project)
		}
	}
	var unchanged storage.Project
	api.DB.First(&unchanged, shared.ID)
	if unchanged.OwnerID != nil {
		t.Fatal("shared ownership changed")
	}
	var savedBuild storage.Build
	if err := api.DB.First(&savedBuild, build.ID).Error; err != nil || savedBuild.Status != "running" || savedBuild.TriggeredBy != user.Username {
		t.Fatal(savedBuild, err)
	}
	if err := api.DB.First(&event, event.ID).Error; err != nil || event.UserID == nil || *event.UserID != user.ID {
		t.Fatal(event, err)
	}
	if err := api.DB.First(&history, history.ID).Error; err != nil || history.Username != user.Username {
		t.Fatal(history, err)
	}
	response := req(handler, "GET", "/api/projects", ownerToken, "")
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"name":"first"`) || !strings.Contains(response.Body.String(), `"name":"second"`) {
		t.Fatal(response.Body.String())
	}
	var audit storage.AuditEvent
	if err := api.DB.Where("action = ? AND outcome = ?", "user.delete", "success").First(&audit).Error; err != nil {
		t.Fatal(err)
	}
	if audit.AffectedCount == nil || *audit.AffectedCount != 2 || len(audit.Fields) != 1 || audit.Fields[0] != "transfer_owner_id" {
		t.Fatal(audit)
	}
}

func TestDeleteUserRollback(t *testing.T) {
	api, handler, project, admin := fixture(t)
	user, token := permissionUser(t, api, storage.User{Username: "owner", Role: "viewer"})
	if err := api.DB.Model(&project).Update("owner_id", user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := api.DB.Exec("CREATE TRIGGER fail_user_delete BEFORE DELETE ON users BEGIN SELECT RAISE(ABORT, 'test failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	response := req(handler, "DELETE", fmt.Sprintf("/api/users/%d", user.ID), admin, `{"transfer_owner_id":1}`)
	if response.Code < 400 {
		t.Fatal(response.Code)
	}
	if err := api.DB.First(&project, project.ID).Error; err != nil || project.OwnerID == nil || *project.OwnerID != user.ID {
		t.Fatal(project, err)
	}
	if response := req(handler, "GET", "/api/me", token, ""); response.Code != 200 {
		t.Fatal("rollback lost user/session", response.Code)
	}
	var audit storage.AuditEvent
	if err := api.DB.Where("action = ?", "user.delete").First(&audit).Error; err != nil || audit.Outcome != "failure" {
		t.Fatal(audit, err)
	}
}

func TestConcurrentUserDeletion(t *testing.T) {
	api, handler, _, admin := fixture(t)
	other, token := permissionUser(t, api, storage.User{Username: "other-admin", Role: "admin", PasswordHash: "fixture-other-admin-hash"})
	start := make(chan struct{})
	responses := make(chan int, 2)
	var workers sync.WaitGroup
	for _, operation := range []struct{ path, token string }{{fmt.Sprintf("/api/users/%d", other.ID), admin}, {"/api/users/1", token}} {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			responses <- req(handler, "DELETE", operation.path, operation.token, "").Code
		}()
	}
	close(start)
	workers.Wait()
	close(responses)
	successes := 0
	for code := range responses {
		if code == 204 {
			successes++
		} else if code != 401 && code != 403 {
			t.Fatal(code)
		}
	}
	var admins int64
	if err := api.DB.Model(&storage.User{}).Where("role = ?", "admin").Count(&admins).Error; err != nil {
		t.Fatal(err)
	}
	if successes != 1 || admins != 1 {
		t.Fatal(successes, admins)
	}
}

func TestDeleteUserRechecksAdministrator(t *testing.T) {
	api, _, _, _ := fixture(t)
	caller, _ := permissionUser(t, api, storage.User{Username: "stale-admin", Role: "admin"})
	target, _ := permissionUser(t, api, storage.User{Username: "target", Role: "viewer"})
	if err := api.DB.Model(&caller).Update("role", "viewer").Error; err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	requestContext, _ := gin.CreateTestContext(response)
	requestContext.Request = httptest.NewRequest("DELETE", "/api/users/target", strings.NewReader(""))
	requestContext.Params = gin.Params{{Key: "id", Value: fmt.Sprint(target.ID)}}
	// JWT middleware уже пропустил администратора до его понижения другим запросом.
	caller.Role = "admin"
	requestContext.Set("user", caller)
	api.deleteUser(requestContext)
	if response.Code != 403 {
		t.Fatal(response.Code, response.Body.String())
	}
	if err := api.DB.First(&target, target.ID).Error; err != nil {
		t.Fatal(err)
	}
}

func TestDeleteUserConcurrentProjectSave(t *testing.T) {
	api, handler, _, admin := fixture(t)
	user, token := permissionUser(t, api, storage.User{Username: "project-owner", Role: "viewer", CanCreateProjects: true})
	project := storage.Project{Name: "existing-private", OwnerID: &user.ID, RepoURL: "https://example.com/repo.git", TargetBranch: "main", BuildCommand: "true", ArtifactGlob: "*"}
	if err := api.DB.Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var workers sync.WaitGroup
	for _, operation := range []struct {
		method, path, token, body string
		allowed                   []int
	}{
		{"DELETE", fmt.Sprintf("/api/users/%d", user.ID), admin, `{"transfer_owner_id":1}`, []int{204}},
		{"POST", "/api/projects", token, `{"name":"new-private","repo_url":"https://example.com/new.git","webhook_secret":"long-webhook-secret"}`, []int{200, 401}},
		{"PATCH", fmt.Sprintf("/api/projects/%d", project.ID), admin, `{"name":"updated-private"}`, []int{200}},
	} {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			response := req(handler, operation.method, operation.path, operation.token, operation.body)
			for _, code := range operation.allowed {
				if response.Code == code {
					return
				}
			}
			t.Errorf("%s %s: %d %s", operation.method, operation.path, response.Code, response.Body.String())
		}()
	}
	close(start)
	workers.Wait()
	var projects []storage.Project
	if err := api.DB.Where("owner_id IS NOT NULL").Find(&projects).Error; err != nil {
		t.Fatal(err)
	}
	if len(projects) == 0 {
		t.Fatal("lost project")
	}
	for _, saved := range projects {
		if *saved.OwnerID != 1 {
			t.Fatal("stale owner", saved)
		}
	}
}

func TestDeleteUserConcurrentDemotion(t *testing.T) {
	api, handler, _, admin := fixture(t)
	other, token := permissionUser(t, api, storage.User{Username: "other-admin", Role: "admin", PasswordHash: "fixture-other-admin-hash"})
	start := make(chan struct{})
	codes := make(chan int, 2)
	var workers sync.WaitGroup
	workers.Add(2)
	go func() { defer workers.Done(); <-start; codes <- req(handler, "DELETE", "/api/users/1", token, "").Code }()
	go func() {
		defer workers.Done()
		<-start
		codes <- req(handler, "PATCH", fmt.Sprintf("/api/users/%d", other.ID), admin, `{"role":"viewer"}`).Code
	}()
	close(start)
	workers.Wait()
	close(codes)
	successes := 0
	for code := range codes {
		if code == 200 || code == 204 {
			successes++
		} else if code != 401 && code != 403 && code != 404 && code != 409 {
			t.Fatal(code)
		}
	}
	var admins int64
	if err := api.DB.Model(&storage.User{}).Where("role = ?", "admin").Count(&admins).Error; err != nil {
		t.Fatal(err)
	}
	if successes != 1 || admins != 1 {
		t.Fatal(successes, admins)
	}
}
