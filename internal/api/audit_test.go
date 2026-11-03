package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"

	"gitea-builder/internal/storage"
)

func TestAuditMutationMetadataNeverStoresSecrets(t *testing.T) {
	api, handler, _, admin := fixture(t)
	const secret = "audit-secret-value-not-to-be-stored"
	response := req(handler, "POST", "/api/projects", admin, `{"name":"`+secret+`","repo_url":"https://example.org/private.git","webhook_secret":"`+secret+`","git_username":"git","git_token":"`+secret+`","build_command":"echo `+secret+`"}`)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var project storage.Project
	json.Unmarshal(response.Body.Bytes(), &project)
	response = req(handler, "PATCH", fmt.Sprintf("/api/projects/%d?token=%s", project.ID, secret), admin, `{"build_command":"echo replaced","git_username":"git","git_token":"`+secret+`"}`)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	request := httptest.NewRequest("PATCH", fmt.Sprintf("/api/projects/%d", project.ID), strings.NewReader(`{"build_command":"make"}`))
	request.Header.Set("Authorization", "Bearer "+admin)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Request-ID", secret)
	request.Header.Set("X-Forwarded-For", secret)
	output := httptest.NewRecorder()
	handler.ServeHTTP(output, request)
	if output.Code != 200 {
		t.Fatal(output.Code)
	}
	if response := req(handler, "PATCH", fmt.Sprintf("/api/projects/%d", project.ID), admin, `{"`+secret+`":"ignored"}`); response.Code != 400 {
		t.Fatal("invalid field accepted")
	}
	if response := req(handler, "DELETE", fmt.Sprintf("/api/projects/%d", project.ID), admin, ""); response.Code != 204 {
		t.Fatal(response.Code)
	}
	var records []storage.AuditEvent
	if err := api.DB.Order("id").Find(&records).Error; err != nil {
		t.Fatal(err)
	}
	if len(records) != 5 {
		t.Fatal("missing mutation events", len(records))
	}
	if records[0].Action != "project.create" || records[0].ResourceID == nil || *records[0].ResourceID != project.ID || records[0].ProjectID == nil || records[0].UserID == nil || records[0].Username != "admin" || records[0].StatusCode != 200 {
		t.Fatal("creation identity missing")
	}
	if records[3].Outcome != "failure" || records[3].StatusCode != 400 || len(records[3].Fields) != 0 {
		t.Fatal("invalid request leaked field names")
	}
	if records[4].Action != "project.delete" || records[4].Outcome != "success" {
		t.Fatal("deleted object history missing")
	}
	if records[2].RequestID != output.Header().Get("X-Request-ID") || records[2].RequestID == secret || records[2].IP == secret {
		t.Fatal("client forged audit context")
	}
	fields := strings.Join(records[0].Fields, ",")
	if !strings.Contains(fields, "git_token") || !strings.Contains(fields, "webhook_secret") || !strings.Contains(fields, "build_command") {
		t.Fatal("field names not captured")
	}
	encoded, _ := json.Marshal(records)
	if strings.Contains(string(encoded), secret) || strings.Contains(string(encoded), admin) {
		t.Fatal("audit disclosed request/credentials")
	}
	count := len(records)
	if response := req(handler, "GET", "/api/audit-events", admin, ""); response.Code != 200 || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("audit read failed", response.Code)
	}
	api.DB.Find(&records)
	if len(records) != count {
		t.Fatal("audit read created another event")
	}
}

func TestAuditDeniedActionsAndReadAccess(t *testing.T) {
	api, handler, _, admin := fixture(t)
	_, operator := permissionUser(t, api, storage.User{Username: "audit-operator", Role: "developer"})
	_, viewer := permissionUser(t, api, storage.User{Username: "audit-viewer", Role: "viewer"})
	if response := req(handler, "POST", "/api/projects", "", `{"password":"unauthenticated-secret"}`); response.Code != 401 {
		t.Fatal(response.Code)
	}
	if response := req(handler, "PATCH", "/api/deploy-servers/42", operator, `{"ssh_key":"denied-secret"}`); response.Code != 403 {
		t.Fatal(response.Code)
	}
	for _, token := range []string{operator, viewer} {
		if response := req(handler, "GET", "/api/audit-events", token, ""); response.Code != 403 {
			t.Fatal("audit exposed to non-admin", response.Code)
		}
	}
	if response := req(handler, "GET", "/api/audit-events", "", ""); response.Code != 401 {
		t.Fatal(response.Code)
	}
	var records []storage.AuditEvent
	api.DB.Find(&records)
	if len(records) != 1 || records[0].Action != "deploy_server.update" || records[0].Username != "audit-operator" || records[0].Outcome != "failure" || records[0].StatusCode != 403 || records[0].ResourceID == nil || *records[0].ResourceID != 42 || len(records[0].Fields) != 0 {
		t.Fatal("role denial not captured before handler")
	}
	if response := req(handler, "GET", "/api/audit-events?action=deploy_server.update", admin, ""); response.Code != 200 {
		t.Fatal(response.Code)
	}
}

func TestAuditPromotionAndBulkCancellationMetadata(t *testing.T) {
	api, handler, project, admin := fixture(t)
	environmentTargets(t, api, &project)
	_, operator := permissionUser(t, api, storage.User{Username: "audit-runner", Role: "developer"})
	api.Config.Builder.ArtifactsDir = t.TempDir()
	original := storage.Build{ProjectID: project.ID, Environment: "staging", CommitSHA: strings.Repeat("b", 40), Ref: "main", Status: "success", Priority: "normal"}
	if err := api.DB.Create(&original).Error; err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(api.Config.Builder.ArtifactsDir, fmt.Sprint(original.ID))
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "app"), []byte("tested-artifact"), 0o755)
	manifest, err := storage.ArtifactManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	source := storage.Release{ProjectID: project.ID, BuildID: original.ID, ArtifactBuildID: original.ID, Environment: "staging", CommitSHA: original.CommitSHA, Status: "success", Artifacts: manifest, Targets: []storage.ReleaseTarget{{Host: "stage.internal", Status: "success"}}}
	if err := api.DB.Create(&source).Error; err != nil {
		t.Fatal(err)
	}
	endpoint := fmt.Sprintf("/api/releases/%d/promote", source.ID)
	if response := req(handler, "POST", endpoint, operator, ""); response.Code != 403 {
		t.Fatal(response.Code)
	}
	for range 2 {
		if response := req(handler, "POST", endpoint, admin, ""); response.Code != 202 {
			t.Fatal(response.Code, response.Body.String())
		}
	}
	var events []storage.AuditEvent
	api.DB.Where("action = ?", "release.promote").Order("id").Find(&events)
	if len(events) != 3 || events[0].Outcome != "failure" || events[0].Environment != "production" || events[1].BuildID == nil || events[1].ProjectID == nil || events[1].Environment != "production" || events[1].ResourceID == nil || *events[1].ResourceID != source.ID || events[1].Duplicate == nil || *events[1].Duplicate || events[2].Duplicate == nil || !*events[2].Duplicate {
		t.Fatal("promotion trace incorrect")
	}
	if response := req(handler, "DELETE", "/api/queue", operator, ""); response.Code != 200 {
		t.Fatal(response.Code)
	}
	var aggregate storage.AuditEvent
	api.DB.Where("action = ?", "queue.clear").Order("id DESC").First(&aggregate)
	if aggregate.AffectedCount == nil || *aggregate.AffectedCount != 0 {
		t.Fatal("bulk cancellation incorrectly claimed production cancellation")
	}
	if response := req(handler, "DELETE", "/api/queue", admin, ""); response.Code != 200 {
		t.Fatal(response.Code)
	}
	// Сбрасываем первичный ключ, чтобы новый запрос не ограничивался предыдущей записью.
	aggregate = storage.AuditEvent{}
	api.DB.Where("action = ?", "queue.clear").Order("id DESC").First(&aggregate)
	if aggregate.AffectedCount == nil || *aggregate.AffectedCount != 1 {
		t.Fatal("bulk cancellation count missing")
	}
}

func TestAuditSearchFiltersPaginationAndInvalidQueries(t *testing.T) {
	api, handler, _, admin := fixture(t)
	projectID := uint(77)
	actorID, buildID := uint(13), uint(91)
	for index := range 3 {
		record := storage.AuditEvent{UserID: &actorID, BuildID: &buildID, Username: []string{"alice", "alice%", "bob"}[index], ActorType: "user", Action: "project.update", ResourceType: "project", ProjectID: &projectID, ResourceID: &projectID, Environment: "staging", Fields: []string{}, Outcome: "success", StatusCode: 200, IP: "192.0.2.10", RequestID: fmt.Sprintf("request-%d", index), CreatedAt: time.Now().Add(time.Duration(index) * time.Second)}
		if err := api.DB.Create(&record).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, query := range []string{"q=alice%25", "q=request-1", "q=192.0.2.10&action=project.update&project_id=77&environment=staging&actor_type=user&outcome=success", "resource_type=project&resource_id=77", "user_id=13&build_id=91", "from=" + time.Now().Add(-time.Hour).UTC().Format(time.RFC3339) + "&to=" + time.Now().Add(time.Hour).UTC().Format(time.RFC3339)} {
		response := req(handler, "GET", "/api/audit-events?"+query, admin, "")
		if response.Code != 200 {
			t.Fatal(query, response.Code)
		}
		var page struct {
			Items []storage.AuditEvent `json:"items"`
		}
		json.Unmarshal(response.Body.Bytes(), &page)
		expected := 3
		if strings.HasPrefix(query, "q=alice") || strings.HasPrefix(query, "q=request-1") {
			expected = 1
		}
		if len(page.Items) != expected {
			t.Fatal("filter count", query, len(page.Items))
		}
	}
	response := req(handler, "GET", "/api/audit-events?limit=2", admin, "")
	var page struct {
		Items  []storage.AuditEvent `json:"items"`
		Cursor string               `json:"next_cursor"`
	}
	json.Unmarshal(response.Body.Bytes(), &page)
	if len(page.Items) != 2 || page.Cursor == "" {
		t.Fatal("first page incorrect")
	}
	response = req(handler, "GET", "/api/audit-events?limit=2&cursor="+page.Cursor, admin, "")
	json.Unmarshal(response.Body.Bytes(), &page)
	if len(page.Items) != 1 || page.Cursor != "" {
		t.Fatal("next page incorrect")
	}
	for _, query := range []string{"action=unknown", "outcome=unknown", "resource_type=unknown", "environment=unknown", "actor_type=unknown", "project_id=-1", "resource_id=0", "user_id=bogus", "build_id=99999999999999999999999", "cursor=0", "cursor=bogus", "from=bad", "to=bad", "from=2026-10-24T00:00:00Z&to=2026-10-23T00:00:00Z", "q=" + strings.Repeat("x", 257)} {
		if response := req(handler, "GET", "/api/audit-events?"+query, admin, ""); response.Code != 400 {
			t.Fatal("invalid audit query accepted", query, response.Code)
		}
	}
}

func TestAuditPersistenceAfterCancellationAndFailurePolicy(t *testing.T) {
	api, handler, project, admin := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	requestContext, _ := gin.CreateTestContext(httptest.NewRecorder())
	requestContext.Request = httptest.NewRequest("POST", "/api/projects", nil).WithContext(ctx)
	api.recordAuditEvent(requestContext, storage.AuditEvent{ActorType: "user", Username: "snapshot", Action: "project.create", ResourceType: "project"}, 200)
	var count int64
	api.DB.Model(&storage.AuditEvent{}).Count(&count)
	if count != 1 {
		t.Fatal("client cancellation suppressed audit")
	}
	if err := api.DB.Migrator().DropTable(&storage.AuditEvent{}); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, nil)))
	defer slog.SetDefault(previous)
	if response := req(handler, "PATCH", fmt.Sprintf("/api/projects/%d", project.ID), admin, `{"build_command":"echo audit-secret-must-not-leak"}`); response.Code != 200 {
		t.Fatal("audit failure changed completed operation", response.Code)
	}
	if !strings.Contains(output.String(), "action audit persistence failed") || strings.Contains(output.String(), "audit-secret-must-not-leak") {
		t.Fatal("audit failure diagnostics missing or disclosed data")
	}
}

func TestAuditRecordsPanicAsFailureWithoutPanicText(t *testing.T) {
	for _, committed := range []bool{false, true} {
		api, _, _, _ := fixture(t)
		engine := gin.New()
		engine.Use(gin.RecoveryWithWriter(io.Discard), func(ctx *gin.Context) { ctx.Set("user", storage.User{ID: 1, Username: "actor"}) }, api.auditActions())
		engine.POST("/api/projects", func(ctx *gin.Context) {
			if committed {
				ctx.String(200, "already sent")
			}
			panic("do-not-store-panic-content")
		})
		response := req(engine, "POST", "/api/projects", "", "")
		expected := 500
		if committed {
			expected = 200
		}
		if response.Code != expected {
			t.Fatal(response.Code)
		}
		var record storage.AuditEvent
		if err := api.DB.First(&record).Error; err != nil || record.StatusCode != expected || record.Outcome != "failure" {
			t.Fatal("panic audit missing or HTTP status incorrect", err)
		}
		encoded, _ := json.Marshal(record)
		if strings.Contains(string(encoded), "do-not-store-panic-content") {
			t.Fatal("panic contents disclosed")
		}
	}
}

func TestAuditSignedWebhookHasSystemIdentityAndDeduplication(t *testing.T) {
	api, handler, project, _ := fixture(t)
	const secret = "webhook-payload-not-in-audit"
	body := fmt.Sprintf(`{"ref":"refs/heads/main","after":"%s","head_commit":{"message":"%s","author":{"name":"%s"}}}`, strings.Repeat("c", 40), secret, secret)
	signature := hmac.New(sha256.New, []byte("webhook-secret-long"))
	signature.Write([]byte(body))
	for index := range 3 {
		request := httptest.NewRequest("POST", fmt.Sprintf("/api/webhook/%d", project.ID), strings.NewReader(body))
		request.Header.Set("X-Gitea-Event", "push")
		request.Header.Set("X-Gitea-Signature", hex.EncodeToString(signature.Sum(nil)))
		if index == 2 {
			request.Header.Set("X-Gitea-Signature", "invalid")
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		expected := 202
		if index == 2 {
			expected = 401
		}
		if response.Code != expected {
			t.Fatal(response.Code, response.Body.String())
		}
	}
	var events []storage.AuditEvent
	api.DB.Order("id").Find(&events)
	if len(events) != 2 || events[0].Action != "build.webhook" || events[0].ActorType != "webhook" || events[0].UserID != nil || events[0].Username != "" || events[0].BuildID == nil || events[0].ProjectID == nil || *events[0].ProjectID != project.ID || events[0].Duplicate == nil || *events[0].Duplicate || events[1].Duplicate == nil || !*events[1].Duplicate {
		t.Fatal("webhook audit identity or deduplication incorrect")
	}
	encoded, _ := json.Marshal(events)
	if strings.Contains(string(encoded), secret) {
		t.Fatal("webhook payload disclosed")
	}
}

func TestAuditS3SecretsAndPasswordChanges(t *testing.T) {
	api, handler, _, admin := fixture(t)
	const secret = "audit-s3-credentials-must-remain-private"
	payload := fmt.Sprintf(`{"kind":"s3","name":"audit-S3","s3_bucket":"audit-bucket","s3_region":"us-east-1","s3_access_key":"%s","s3_secret_key":"%s","s3_session_token":"%s"}`, secret, secret, secret)
	response := req(handler, "POST", "/api/deploy-servers", admin, payload)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var server storage.DeployServer
	json.Unmarshal(response.Body.Bytes(), &server)
	if response := req(handler, "PATCH", fmt.Sprintf("/api/deploy-servers/%d", server.ID), admin, fmt.Sprintf(`{"s3_secret_key":"%s-rotated"}`, secret)); response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	if response := req(handler, "DELETE", fmt.Sprintf("/api/deploy-servers/%d", server.ID), admin, ""); response.Code != 204 {
		t.Fatal(response.Code)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("old-audit-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	api.DB.Model(&storage.User{}).Where("username = ?", "admin").Update("password_hash", string(hash))
	if response := req(handler, "POST", "/api/me/password", admin, `{"current_password":"old-audit-password","new_password":"new-audit-password"}`); response.Code != 204 {
		t.Fatal(response.Code)
	}
	var events []storage.AuditEvent
	api.DB.Order("id").Find(&events)
	if len(events) != 4 {
		t.Fatal("missing server/password audit")
	}
	for _, event := range events[:3] {
		if event.ResourceType != "deploy_server" || event.ResourceID == nil || *event.ResourceID != server.ID {
			t.Fatal("server identity not recorded")
		}
	}
	if events[3].Action != "user.password" || events[3].ResourceID == nil || events[3].UserID == nil || *events[3].ResourceID != *events[3].UserID {
		t.Fatal("password rotation identity not recorded")
	}
	encoded, _ := json.Marshal(events)
	for _, value := range []string{secret, "old-audit-password", "new-audit-password", string(hash)} {
		if strings.Contains(string(encoded), value) {
			t.Fatal("secret disclosed in action audit")
		}
	}
}
