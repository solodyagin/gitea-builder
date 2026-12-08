package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func setupWorker(t *testing.T, handler http.HandlerFunc) (*Worker, storage.Project) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	settings := config.Notifications{Enabled: true, BuilderURL: "https://builder.example", Channels: []config.NotificationChannel{{Name: "operations", URL: server.URL + "/private-path", Secret: strings.Repeat("private-key-", 4), AllowPersonalProjects: true}}}
	worker := New(db, settings)
	t.Cleanup(worker.client.CloseIdleConnections)
	return worker, project
}

func addRule(t *testing.T, db *gorm.DB, project storage.Project, environment string, events ...string) storage.NotificationRule {
	t.Helper()
	rule := storage.NotificationRule{ProjectID: project.ID, Environment: environment, Channel: "operations", Enabled: true, Events: events}
	if err := db.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}
	return rule
}

func addEvent(t *testing.T, db *gorm.DB, project storage.Project, status, environment string, promotion, rollback bool) storage.BuildEvent {
	t.Helper()
	build := storage.Build{ProjectID: project.ID, Status: status, Environment: environment, Promotion: promotion, Ref: "main", Priority: "normal", CommitSHA: strings.Repeat("a", 40), CommitMessage: "secret-message", CancelReason: "secret-error"}
	if rollback {
		source := uint(999)
		build.SourceReleaseID = &source
	}
	if err := db.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	event := storage.BuildEvent{BuildID: build.ID, EventType: status, CreatedAt: time.Now(), Payload: "secret-error"}
	if err := db.Create(&event).Error; err != nil {
		t.Fatal(err)
	}
	return event
}

func discover(t *testing.T, worker *Worker) {
	t.Helper()
	if err := worker.discover(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func deliver(t *testing.T, worker *Worker) {
	t.Helper()
	if err := worker.deliver(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestCaptureRecoveryAndProductionWithoutDuplicates(t *testing.T) {
	var received []Payload
	worker, project := setupWorker(t, func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		timestamp := request.Header.Get("X-GB-Timestamp")
		if request.URL.Path != "/private-path" || request.Header.Get("X-GB-Signature") != Signature(strings.Repeat("private-key-", 4), timestamp, string(body)) {
			t.Error("signature or trusted endpoint mismatch")
		}
		var payload Payload
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Error(err)
		}
		if payload.DeliveryID != request.Header.Get("X-GB-Delivery") || payload.Event != request.Header.Get("X-GB-Event") || payload.BuildURL == "" {
			t.Error("missing delivery metadata")
		}
		received = append(received, payload)
		writer.WriteHeader(204)
	})
	addRule(t, worker.db, project, "staging", "build.failed", "build.recovered")
	addRule(t, worker.db, project, "production", "build.failed", "build.recovered", "release.promoted", "release.rolled_back", "build.succeeded")
	addEvent(t, worker.db, project, "failed", "staging", false, false)
	addEvent(t, worker.db, project, "success", "production", false, false)
	addEvent(t, worker.db, project, "success", "staging", false, false)
	addEvent(t, worker.db, project, "success", "staging", false, false)
	addEvent(t, worker.db, project, "cancelled", "staging", false, false)
	addEvent(t, worker.db, project, "failed", "production", false, false)
	addEvent(t, worker.db, project, "success", "production", true, false)
	addEvent(t, worker.db, project, "success", "production", false, true)
	discover(t, worker)
	// Повтор discovery после рестарта или повторного чтения журнала не создаёт вторую доставку.
	if err := worker.db.Model(&storage.NotificationCursor{}).Where("id = 1").Update("last_event_id", 0).Error; err != nil {
		t.Fatal(err)
	}
	discover(t, worker)
	deliver(t, worker)
	deliver(t, worker)
	if len(received) != 6 {
		t.Fatalf("unexpected notification count: %d", len(received))
	}
	counts := map[string]int{}
	for _, payload := range received {
		counts[payload.Event]++
		if payload.Event == "release.promoted" && !Matches([]string{"build.recovered"}, payload.Events) {
			t.Fatal("promotion lost recovery metadata")
		}
		encoded, _ := json.Marshal(payload)
		for _, secret := range []string{"secret-message", "secret-error", "private-key-", "private-path", project.RepoURL, project.BuildCommand} {
			if strings.Contains(string(encoded), secret) {
				t.Fatal("payload contains secret or configuration")
			}
		}
	}
	if counts["build.failed"] != 2 || counts["build.recovered"] != 1 || counts["release.promoted"] != 1 || counts["release.rolled_back"] != 1 || counts["build.succeeded"] != 1 {
		t.Fatal(counts)
	}
	var deliveries []storage.NotificationDelivery
	if err := worker.db.Preload("Attempts").Find(&deliveries).Error; err != nil {
		t.Fatal(err)
	}
	for _, delivery := range deliveries {
		if delivery.Status != "delivered" || len(delivery.Attempts) != 1 || delivery.Attempts[0].StatusCode != 204 {
			t.Fatal("delivery result not recorded")
		}
	}
}

func TestRetrySurvivesRestartAndStopsAtLimit(t *testing.T) {
	var calls int
	var firstBody, firstID string
	worker, project := setupWorker(t, func(writer http.ResponseWriter, request *http.Request) {
		calls++
		body, _ := io.ReadAll(request.Body)
		if calls == 1 {
			firstBody, firstID = string(body), request.Header.Get("X-GB-Delivery")
		} else if firstBody != string(body) || firstID != request.Header.Get("X-GB-Delivery") {
			t.Error("retry changed immutable delivery body/id")
		}
		writer.WriteHeader(503)
		_, _ = writer.Write([]byte("receiver-secret-response"))
	})
	var logs bytes.Buffer
	original := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(original)
	addRule(t, worker.db, project, "", "build.failed")
	addEvent(t, worker.db, project, "failed", "", false, false)
	discover(t, worker)
	deliver(t, worker)
	restarted := New(worker.db, worker.settings)
	defer restarted.client.CloseIdleConnections()
	deliver(t, restarted)
	if calls != 1 {
		t.Fatal("backoff lost after restart")
	}
	for range 7 {
		if err := worker.db.Model(&storage.NotificationDelivery{}).Where("id = ?", firstID).Update("next_attempt_at", time.Now().UTC().Add(-time.Minute)).Error; err != nil {
			t.Fatal(err)
		}
		deliver(t, restarted)
	}
	var delivery storage.NotificationDelivery
	if err := worker.db.Preload("Attempts").First(&delivery, "id = ?", firstID).Error; err != nil {
		t.Fatal(err)
	}
	if calls != 8 || delivery.Status != "failed" || delivery.FinishedAt == nil || delivery.AttemptCount != 8 || len(delivery.Attempts) != 8 || time.Until(delivery.NextAttemptAt) < 4*time.Minute {
		t.Fatal("attempt limit/backoff missing", calls, delivery.Status, delivery.AttemptCount)
	}
	deliver(t, restarted)
	if calls != 8 {
		t.Fatal("failed notification retried beyond limit")
	}
	for _, secret := range []string{"receiver-secret-response", "private-key-", "private-path"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("log exposed secret")
		}
	}
}

func TestPendingDeliveryRespectsRuleAndChannelChanges(t *testing.T) {
	var calls int
	worker, project := setupWorker(t, func(writer http.ResponseWriter, _ *http.Request) { calls++; writer.WriteHeader(200) })
	rule := addRule(t, worker.db, project, "", "build.failed")
	addEvent(t, worker.db, project, "failed", "", false, false)
	discover(t, worker)
	if err := worker.db.Model(&rule).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	deliver(t, worker)
	var delivery storage.NotificationDelivery
	if err := worker.db.First(&delivery).Error; err != nil || delivery.Status != "cancelled" || delivery.ErrorKind != "rule_disabled" || calls != 0 {
		t.Fatal("disabled rule sent notification", err)
	}
	if err := worker.db.Model(&rule).Update("enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	addEvent(t, worker.db, project, "failed", "", false, false)
	discover(t, worker)
	worker.settings.Channels[0].URL += "/different"
	deliver(t, worker)
	if calls != 0 {
		t.Fatal("old notification sent to new URL")
	}
	// Осиротевшие правила сохраняются для истории, но не создают новые доставки.
	worker.settings.Channels = nil
	addEvent(t, worker.db, project, "failed", "", false, false)
	discover(t, worker)
	var cancelled int64
	if err := worker.db.Model(&storage.NotificationDelivery{}).Where("status = ?", "cancelled").Count(&cancelled).Error; err != nil || cancelled != 2 {
		t.Fatal("unavailable channel not recorded", err)
	}
}

func TestDiscoveryIsAtomicAndNewRulesDoNotBackfill(t *testing.T) {
	worker, project := setupWorker(t, func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(200) })
	old := addEvent(t, worker.db, project, "failed", "", false, false)
	rule := addRule(t, worker.db, project, "", "build.failed", "build.recovered")
	if err := worker.db.Model(&rule).Update("after_event_id", old.ID).Error; err != nil {
		t.Fatal(err)
	}
	addEvent(t, worker.db, project, "success", "", false, false)
	discover(t, worker)
	var count int64
	if err := worker.db.Model(&storage.NotificationDelivery{}).Where("event = ?", "build.recovered").Count(&count).Error; err != nil || count != 1 {
		t.Fatal("future recovery missing", err)
	}
	var cursor storage.NotificationCursor
	worker.db.First(&cursor, 1)
	previousCursor := cursor.LastEventID
	addEvent(t, worker.db, project, "failed", "", false, false)
	if err := worker.db.Exec("DROP TABLE notification_deliveries").Error; err != nil {
		t.Fatal(err)
	}
	if err := worker.discover(context.Background()); err == nil {
		t.Fatal("outbox failure ignored")
	}
	worker.db.First(&cursor, 1)
	if cursor.LastEventID != previousCursor {
		t.Fatal("cursor advanced without durable delivery")
	}
}

func TestRedirectAndCancellationDoNotLeakOrAcknowledge(t *testing.T) {
	var forwarded atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { forwarded.Add(1); writer.WriteHeader(200) }))
	defer target.Close()
	worker, project := setupWorker(t, func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, target.URL, 307)
	})
	addRule(t, worker.db, project, "", "build.failed")
	addEvent(t, worker.db, project, "failed", "", false, false)
	discover(t, worker)
	deliver(t, worker)
	var delivery storage.NotificationDelivery
	if err := worker.db.First(&delivery).Error; err != nil || delivery.Status != "pending" || delivery.ErrorKind != "http_error" || forwarded.Load() != 0 {
		t.Fatal("redirect followed or acknowledged", err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	blocking, project := setupWorker(t, func(writer http.ResponseWriter, _ *http.Request) { close(started); <-release; writer.WriteHeader(204) })
	defer close(release)
	addRule(t, blocking.db, project, "", "build.failed")
	addEvent(t, blocking.db, project, "failed", "", false, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { blocking.Run(ctx); close(done) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not start HTTP")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not cancel HTTP")
	}
	var attempts int64
	if err := blocking.db.Model(&storage.NotificationAttempt{}).Count(&attempts).Error; err != nil || attempts != 0 {
		t.Fatal("cancelled HTTP acknowledged", err)
	}
	New(nil, config.Notifications{}).Run(context.Background())
}

func TestSignatureBindsTimestampAndBytes(t *testing.T) {
	signature := Signature("secret", "123", `{"version":1}`)
	if signature != "sha256=a289b176a0e0e78e18bf4905c14266f3691400630e1094a8eb2b974c9a4b8857" {
		t.Fatalf("signature format/algorithm changed: %s", signature)
	}
	if signature == Signature("secret", "124", `{"version":1}`) || signature == Signature("secret", "123", `{"version": 1}`) {
		t.Fatal("timestamp/body not bound by signature")
	}
}

func TestRecoveryUsesCompletionOrderAndSanitizesCommit(t *testing.T) {
	worker, project := setupWorker(t, func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(204) })
	addRule(t, worker.db, project, "", "build.recovered")
	older := storage.Build{ProjectID: project.ID, Status: "success", CommitSHA: "secret-non-sha-input", Ref: "main", Priority: "normal"}
	newer := storage.Build{ProjectID: project.ID, Status: "failed", CommitSHA: strings.Repeat("a", 40), Ref: "main", Priority: "normal"}
	if err := worker.db.Create(&older).Error; err != nil {
		t.Fatal(err)
	}
	if err := worker.db.Create(&newer).Error; err != nil {
		t.Fatal(err)
	}
	for _, event := range []storage.BuildEvent{{BuildID: newer.ID, EventType: "failed"}, {BuildID: older.ID, EventType: "success"}} {
		if err := worker.db.Create(&event).Error; err != nil {
			t.Fatal(err)
		}
	}
	discover(t, worker)
	var delivery storage.NotificationDelivery
	if err := worker.db.First(&delivery).Error; err != nil || delivery.Event != "build.recovered" || delivery.BuildID == nil || *delivery.BuildID != older.ID || strings.Contains(delivery.Payload, "secret-non-sha-input") {
		t.Fatal("recovery used build order or disclosed non-SHA input", err)
	}
}

func TestHTTPTimeoutIsRecordedAsRetryableNetworkError(t *testing.T) {
	release := make(chan struct{})
	worker, project := setupWorker(t, func(writer http.ResponseWriter, _ *http.Request) { <-release; writer.WriteHeader(204) })
	defer close(release)
	worker.client.Timeout = 20 * time.Millisecond
	addRule(t, worker.db, project, "", "build.failed")
	addEvent(t, worker.db, project, "failed", "", false, false)
	discover(t, worker)
	deliver(t, worker)
	var delivery storage.NotificationDelivery
	if err := worker.db.Preload("Attempts").First(&delivery).Error; err != nil || delivery.Status != "pending" || delivery.ErrorKind != "network_error" || len(delivery.Attempts) != 1 || delivery.Attempts[0].StatusCode != 0 {
		t.Fatal("timeout was acknowledged or lost retry", err)
	}
}
