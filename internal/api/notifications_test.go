package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"gitea-builder/internal/config"
	"gitea-builder/internal/notifications"
	"gitea-builder/internal/storage"
)

func notificationSettings() config.Notifications {
	return config.Notifications{Enabled: true, BuilderURL: "https://builder.example", Channels: []config.NotificationChannel{{Name: "operations", URL: "https://receiver.example/private-endpoint", Secret: strings.Repeat("private-signing-secret", 3)}}}
}

func TestNotificationRulesAndTestRequireManagementPermission(t *testing.T) {
	api, handler, project, admin := fixture(t)
	api.Config.Notifications = notificationSettings()
	path := fmt.Sprintf("/api/projects/%d/notifications", project.ID)
	body := `{"rules":[{"environment":"","channel":"operations","enabled":true,"events":["build.failed","build.recovered"]}]}`
	for _, role := range []string{"developer", "viewer"} {
		user := storage.User{Username: role, Role: role}
		api.DB.Create(&user)
		tokens, err := api.Auth.Issue(user.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, endpoint := range []struct{ method, suffix, body string }{{"GET", "", ""}, {"PUT", "", body}, {"GET", "/deliveries", ""}, {"POST", "/test", `{"channel":"operations"}`}} {
			response := req(handler, endpoint.method, path+endpoint.suffix, tokens.Access, endpoint.body)
			if response.Code != 403 {
				t.Fatalf("%s could %s %s: %d", role, endpoint.method, endpoint.suffix, response.Code)
			}
		}
	}
	owner := storage.User{Username: "owner", Role: "viewer"}
	api.DB.Create(&owner)
	api.DB.Model(&project).Update("owner_id", owner.ID)
	tokens, _ := api.Auth.Issue(owner.ID)
	if response := req(handler, "PUT", path, tokens.Access, body); response.Code != 400 {
		t.Fatal("personal project used shared-only channel", response.Code)
	}
	api.Config.Notifications.Channels[0].AllowPersonalProjects = true
	if response := req(handler, "PUT", path, tokens.Access, body); response.Code != 204 {
		t.Fatal("owner could not manage subscriptions", response.Code, response.Body.String())
	}
	for _, token := range []string{tokens.Access, admin} {
		if response := req(handler, "GET", path, token, ""); response.Code != 200 || response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(response.Code)
		}
	}
	stranger := storage.User{Username: "stranger", Role: "developer"}
	api.DB.Create(&stranger)
	otherTokens, _ := api.Auth.Issue(stranger.ID)
	if response := req(handler, "GET", path, otherTokens.Access, ""); response.Code != 404 {
		t.Fatal("private project existence disclosed", response.Code)
	}
	if response := req(handler, "GET", path, "", ""); response.Code != 401 {
		t.Fatal("anonymous read allowed")
	}
}

func TestNotificationConfigurationValidationAndAudit(t *testing.T) {
	api, handler, project, admin := fixture(t)
	api.Config.Notifications = notificationSettings()
	path := fmt.Sprintf("/api/projects/%d/notifications", project.ID)
	for _, body := range []string{
		`{}`, `{"rules":null}`, `{"rules":[{"channel":"operations","enabled":true,"events":[]}]}`,
		`{"rules":[{"channel":"operations","enabled":true,"environment":"staging","events":["build.failed"]}]}`,
		`{"rules":[{"channel":"unknown","enabled":true,"events":["build.failed"]}]}`,
		`{"rules":[{"channel":"operations","enabled":true,"events":["unknown"]}]}`,
		`{"rules":[{"channel":"operations","events":["build.failed"]},{"channel":"operations","events":["build.failed"]}]}`,
	} {
		if response := req(handler, "PUT", path, admin, body); response.Code != 400 {
			t.Fatal("invalid rules accepted", response.Code, body)
		}
	}
	event := storage.BuildEvent{BuildID: 0}
	build, _, err := api.Queue.Enqueue(storage.Build{ProjectID: project.ID, CommitSHA: strings.Repeat("a", 40)}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := api.DB.Order("id DESC").First(&event).Error; err != nil {
		t.Fatal(err)
	}
	body := `{"rules":[{"channel":"operations","enabled":true,"events":["build.recovered","build.failed"]}]}`
	if response := req(handler, "PUT", path, admin, body); response.Code != 204 {
		t.Fatal(response.Code, response.Body.String())
	}
	var rule storage.NotificationRule
	api.DB.First(&rule)
	if rule.AfterEventID != event.ID {
		t.Fatal("new rule would backfill prior events")
	}
	api.DB.Create(&storage.BuildEvent{BuildID: build.ID, EventType: "failed"})
	if response := req(handler, "PUT", path, admin, body); response.Code != 204 {
		t.Fatal(response.Code)
	}
	var unchanged storage.NotificationRule
	api.DB.First(&unchanged)
	if unchanged.ID != rule.ID || unchanged.AfterEventID != rule.AfterEventID {
		t.Fatal("unchanged rule lost undelivered events")
	}
	response := req(handler, "GET", path, admin, "")
	for _, secret := range []string{api.Config.Notifications.Channels[0].Secret, "private-endpoint", "receiver.example"} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatal("channel configuration exposed")
		}
	}
	if response := req(handler, "PUT", path, admin, `{"rules":[]}`); response.Code != 204 {
		t.Fatal(response.Code)
	}
	var count int64
	api.DB.Model(&storage.NotificationRule{}).Count(&count)
	if count != 0 {
		t.Fatal("remove subscriptions failed")
	}
	var audit storage.AuditEvent
	api.DB.Where("action = ? AND outcome = ?", "notification.update", "success").First(&audit)
	if audit.ProjectID == nil || *audit.ProjectID != project.ID || len(audit.Fields) != 1 || audit.Fields[0] != "rules" {
		t.Fatal("audit metadata missing")
	}
}

func TestNotificationTestAndHistoryHidePayloadAndSecrets(t *testing.T) {
	api, handler, project, admin := fixture(t)
	api.Config.Notifications = notificationSettings()
	path := fmt.Sprintf("/api/projects/%d/notifications", project.ID)
	response := req(handler, "POST", path+"/test", admin, `{"channel":"operations","url":"https://attacker.example","message":"client-secret"}`)
	if response.Code != 202 {
		t.Fatal(response.Code, response.Body.String())
	}
	var delivery storage.NotificationDelivery
	if err := api.DB.First(&delivery).Error; err != nil {
		t.Fatal(err)
	}
	if delivery.Event != "notification.test" || delivery.RuleID != nil || delivery.BuildID != nil || delivery.EndpointHash != notifications.EndpointHash(api.Config.Notifications.Channels[0]) || strings.Contains(delivery.Payload, "client-secret") {
		t.Fatal("test payload or configured destination violated")
	}
	attempt := storage.NotificationAttempt{DeliveryID: delivery.ID, Number: 1, StatusCode: 503, ErrorKind: "http_error", CreatedAt: time.Now().UTC()}
	api.DB.Create(&attempt)
	response = req(handler, "GET", path+"/deliveries", admin, "")
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"status_code":503`) {
		t.Fatal("attempt history unavailable", response.Code)
	}
	for _, excluded := range []string{"payload", "endpoint_hash", "private-endpoint", "private-signing-secret", "receiver.example", "client-secret"} {
		if strings.Contains(response.Body.String(), excluded) {
			t.Fatal("history exposed internal data")
		}
	}
	for range 4 {
		if response := req(handler, "POST", path+"/test", admin, `{"channel":"operations"}`); response.Code != 202 {
			t.Fatal(response.Code)
		}
	}
	if response := req(handler, "POST", path+"/test", admin, `{"channel":"operations"}`); response.Code != 429 {
		t.Fatal("test rate limit missing", response.Code)
	}
}

func TestNotificationHistoryCursorDoesNotSkipEqualTimestamps(t *testing.T) {
	api, handler, project, admin := fixture(t)
	api.Config.Notifications = notificationSettings()
	createdAt := time.Now().UTC().Truncate(time.Millisecond)
	for range 52 {
		delivery, err := notifications.NewDelivery(notifications.Payload{ProjectID: project.ID, Event: "notification.test", Events: []string{"notification.test"}, OccurredAt: createdAt}, api.Config.Notifications.Channels[0])
		if err != nil {
			t.Fatal(err)
		}
		delivery.CreatedAt = createdAt
		if err := api.DB.Create(&delivery).Error; err != nil {
			t.Fatal(err)
		}
	}
	path := fmt.Sprintf("/api/projects/%d/notifications/deliveries", project.ID)
	var page struct {
		Items []storage.NotificationDelivery `json:"items"`
		Next  string                         `json:"next_cursor"`
	}
	first := req(handler, "GET", path, admin, "")
	if err := json.Unmarshal(first.Body.Bytes(), &page); err != nil || len(page.Items) != 50 || page.Next == "" {
		t.Fatal("invalid first page", err)
	}
	second := req(handler, "GET", path+"?cursor="+page.Next, admin, "")
	if err := json.Unmarshal(second.Body.Bytes(), &page); err != nil || len(page.Items) != 2 || page.Next != "" {
		t.Fatal("same-time rows skipped by cursor", err, second.Body.String())
	}
	if response := req(handler, "GET", path+"?cursor=bad", admin, ""); response.Code != 400 {
		t.Fatal("invalid cursor accepted")
	}
}

func TestEmailChannelUsesConfiguredRecipientsAndHidesSMTP(t *testing.T) {
	api, handler, project, admin := fixture(t)
	api.Config.Notifications = config.Notifications{Enabled: true, BuilderURL: "https://builder.example", SMTP: config.NotificationSMTP{Address: "smtp.private.example:587", From: "builder@private.example", Username: "smtp-user", Password: "smtp-secret"}, Channels: []config.NotificationChannel{{Name: "mail", Type: "email", To: []string{"recipient@private.example"}}}}
	path := fmt.Sprintf("/api/projects/%d/notifications", project.ID)
	if response := req(handler, "PUT", path, admin, `{"rules":[{"channel":"mail","enabled":true,"events":["build.failed"]}]}`); response.Code != 204 {
		t.Fatal("email rule rejected", response.Code)
	}
	response := req(handler, "POST", path+"/test", admin, `{"channel":"mail","to":["attacker@example.com"],"smtp":{"address":"attacker.example:25"}}`)
	if response.Code != 202 {
		t.Fatal("email test rejected", response.Code)
	}
	var delivery storage.NotificationDelivery
	if err := api.DB.First(&delivery).Error; err != nil || delivery.EndpointHash != notifications.EndpointHash(api.Config.Notifications.Channels[0]) {
		t.Fatal("email destination overridden", err)
	}
	for _, suffix := range []string{"", "/deliveries"} {
		response := req(handler, "GET", path+suffix, admin, "")
		if response.Code != 200 {
			t.Fatal(response.Code)
		}
		for _, private := range []string{"private.example", "smtp-user", "smtp-secret", "attacker.example", "endpoint_hash", "payload"} {
			if strings.Contains(response.Body.String(), private) {
				t.Fatal("email configuration leaked")
			}
		}
	}
}
