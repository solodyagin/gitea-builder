package gitea

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"gitea-builder/internal/config"
	"gitea-builder/internal/queue"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func newFixture(t *testing.T, handler http.HandlerFunc) (*gorm.DB, *Reporter, storage.Project) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	db := testutil.DB(t)
	settings := config.Gitea{Enabled: true, URL: server.URL + "/gitea/", BuilderURL: "https://builder.example/", Token: "token-do-not-leak", Repositories: []string{"team/repo"}}
	project := testutil.Project(t, db)
	if err := db.Model(&project).Update("repo_url", server.URL+"/gitea/team/repo.git").Error; err != nil {
		t.Fatal(err)
	}
	return db, New(db, settings), project
}

func synchronize(t *testing.T, reporter *Reporter) {
	t.Helper()
	if err := reporter.sync(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestStatusMapping(t *testing.T) {
	for status, state := range map[string]string{"pending": "pending", "running": "pending", "cancel_requested": "pending", "success": "success", "failed": "failure", "cancelled": "error", "skipped": "error"} {
		build := storage.Build{ID: 12, ProjectID: 7, CommitSHA: strings.Repeat("A", 40), Status: status, Environment: "production", CommitMessage: "secret", CancelReason: "secret"}
		payload, valid := statusFor(build, "https://builder.example")
		encoded, _ := json.Marshal(payload)
		if !valid || payload.State != state || payload.Context != "gitea-builder/project-7/production" || payload.TargetURL != "https://builder.example/builds/12" || strings.Contains(string(encoded), "secret") {
			t.Fatalf("wrong mapping for %s: %+v", status, payload)
		}
	}
	for _, build := range []storage.Build{
		{CommitSHA: "main", Status: "running"},
		{CommitSHA: strings.Repeat("a", 40), Status: "unknown"},
		{CommitSHA: strings.Repeat("a", 40), Status: "success", Environment: "unexpected"},
	} {
		if _, valid := statusFor(build, "https://builder.example"); valid {
			t.Fatal("invalid build status/commit/environment accepted")
		}
	}
	if _, valid := statusFor(storage.Build{CommitSHA: strings.Repeat("a", 64), Status: "success"}, "https://builder.example"); !valid {
		t.Fatal("SHA-256 commit rejected")
	}
}

func TestQueueLifecycleAndLatestRetryWins(t *testing.T) {
	var received []commitStatus
	db, reporter, project := newFixture(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != "POST" || request.URL.Path != "/gitea/api/v1/repos/team/repo/statuses/"+strings.Repeat("a", 40) || request.Header.Get("Authorization") != "token token-do-not-leak" {
			t.Error("unexpected request method/path/authentication")
		}
		var payload commitStatus
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		received = append(received, payload)
		writer.WriteHeader(201)
	})
	buildQueue := queue.New(db, nil, 1, time.Minute, "replace")
	build, duplicate, err := buildQueue.Enqueue(storage.Build{ProjectID: project.ID, CommitSHA: strings.Repeat("a", 40)}, false)
	if err != nil || duplicate {
		t.Fatal(err)
	}
	synchronize(t, reporter)
	synchronize(t, reporter)
	if len(received) != 1 || received[0].State != "pending" {
		t.Fatal(received)
	}
	if err := db.Model(&build).Update("status", "running").Error; err != nil {
		t.Fatal(err)
	}
	synchronize(t, reporter)
	if err := buildQueue.Cancel(build.ID, "secret-cancellation-text"); err != nil {
		t.Fatal(err)
	}
	synchronize(t, reporter)
	if err := buildQueue.Recover(); err != nil {
		t.Fatal(err)
	}
	synchronize(t, reporter)
	if len(received) != 4 || received[2].Description != "Cancellation requested" || received[3].State != "failure" {
		t.Fatal(received)
	}
	build, duplicate, err = buildQueue.Enqueue(build, true)
	if err != nil || duplicate {
		t.Fatal(err)
	}
	synchronize(t, reporter)
	if err := db.Model(&build).Update("status", "success").Error; err != nil {
		t.Fatal(err)
	}
	synchronize(t, reporter)
	// Даже позднее изменение старого задания не перезаписывает успешный retry.
	if err := db.Model(&storage.Build{}).Where("id < ?", build.ID).Update("status", "cancelled").Error; err != nil {
		t.Fatal(err)
	}
	synchronize(t, reporter)
	if len(received) != 6 || received[5].State != "success" || !strings.HasSuffix(received[5].TargetURL, fmt.Sprintf("/builds/%d", build.ID)) {
		t.Fatal(received)
	}
	// Изменение публичного адреса требует повторной доставки уже успешного статуса.
	settings := reporter.settings
	settings.BuilderURL = "https://new-builder.example"
	synchronize(t, New(db, settings))
	if len(received) != 7 || !strings.HasPrefix(received[6].TargetURL, settings.BuilderURL) {
		t.Fatal(received)
	}
}

func TestDurableRetryBackoffAndSafeLogs(t *testing.T) {
	var calls int
	responseCode := 503
	db, reporter, project := newFixture(t, func(writer http.ResponseWriter, _ *http.Request) {
		calls++
		writer.WriteHeader(responseCode)
		_, _ = writer.Write([]byte("token-do-not-leak server-secret"))
	})
	var logs bytes.Buffer
	original := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(original)
	build := storage.Build{ProjectID: project.ID, CommitSHA: strings.Repeat("a", 40), Ref: "main", Status: "pending", Priority: "normal"}
	if err := db.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	synchronize(t, reporter)
	// Новый процесс читает checkpoint, не повторяя запрос до истечения задержки.
	reporter = New(db, reporter.settings)
	synchronize(t, reporter)
	if calls != 1 {
		t.Fatal("backoff lost after restart")
	}
	var delivery storage.GiteaDelivery
	if err := db.First(&delivery).Error; err != nil || delivery.Succeeded || delivery.Attempts != 1 {
		t.Fatal(delivery, err)
	}
	// Новое состояние обходит задержку старого pending, не отправляя устаревший запрос.
	if err := db.Model(&build).Update("status", "failed").Error; err != nil {
		t.Fatal(err)
	}
	synchronize(t, reporter)
	if calls != 2 {
		t.Fatal("new state delayed by previous failure")
	}
	for attempt := 2; attempt <= 9; attempt++ {
		if err := db.Model(&storage.GiteaDelivery{}).Where("build_id = ?", build.ID).Update("next_attempt_at", time.Now().UTC().Add(-time.Minute)).Error; err != nil {
			t.Fatal(err)
		}
		synchronize(t, reporter)
	}
	if err := db.First(&delivery).Error; err != nil || delivery.Attempts != 8 || time.Until(delivery.NextAttemptAt) < 4*time.Minute || time.Until(delivery.NextAttemptAt) > 5*time.Minute {
		t.Fatal("backoff is not capped", delivery, err)
	}
	responseCode = 201
	if err := db.Model(&delivery).Update("next_attempt_at", time.Now().UTC().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	synchronize(t, New(db, reporter.settings))
	callsAfterSuccess := calls
	synchronize(t, New(db, reporter.settings))
	if calls != callsAfterSuccess {
		t.Fatal("successful delivery repeated after restart")
	}
	encoded, _ := json.Marshal(delivery)
	for _, secret := range []string{"token-do-not-leak", "server-secret", reporter.settings.URL} {
		if strings.Contains(logs.String(), secret) || strings.Contains(string(encoded), secret) {
			t.Fatal("delivery metadata or logs exposed a secret")
		}
	}
	if !strings.Contains(logs.String(), "status_code=503") {
		t.Fatal("failure was not observable")
	}
}

func TestRedirectNeverReceivesToken(t *testing.T) {
	var forwarded atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { forwarded.Add(1); writer.WriteHeader(201) }))
	defer target.Close()
	db, reporter, project := newFixture(t, func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, target.URL, http.StatusTemporaryRedirect)
	})
	build := storage.Build{ProjectID: project.ID, CommitSHA: strings.Repeat("a", 40), Ref: "main", Status: "success", Priority: "normal"}
	if err := db.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	synchronize(t, reporter)
	var delivery storage.GiteaDelivery
	if err := db.First(&delivery).Error; err != nil || delivery.Succeeded || forwarded.Load() != 0 {
		t.Fatal("redirect followed or incorrectly acknowledged", err)
	}
}

func TestRunCancellationAndDisabledIntegration(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	db, reporter, project := newFixture(t, func(writer http.ResponseWriter, _ *http.Request) { close(started); <-release; writer.WriteHeader(201) })
	defer close(release)
	build := storage.Build{ProjectID: project.ID, CommitSHA: strings.Repeat("a", 40), Ref: "main", Status: "success", Priority: "normal"}
	if err := db.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { reporter.Run(ctx); close(done) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("HTTP request did not stop with worker")
	}
	var count int64
	if err := db.Model(&storage.GiteaDelivery{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("cancelled delivery acknowledged", err)
	}
	// Отключённая интеграция возвращается без обращения к БД/сети.
	New(nil, config.Gitea{}).Run(context.Background())
}

func TestContextsPaginationAndUntrustedRepositories(t *testing.T) {
	var received []commitStatus
	db, reporter, project := newFixture(t, func(writer http.ResponseWriter, request *http.Request) {
		var payload commitStatus
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		received = append(received, payload)
		writer.WriteHeader(201)
	})
	builds := make([]storage.Build, 0, 105)
	for index := range 105 {
		builds = append(builds, storage.Build{ProjectID: project.ID, CommitSHA: fmt.Sprintf("%040x", index+1), Ref: "main", Status: "success", Priority: "normal"})
	}
	builds[1].CommitSHA, builds[1].Environment = builds[0].CommitSHA, "staging"
	builds[2].CommitSHA, builds[2].Environment = builds[0].CommitSHA, "production"
	if err := db.Create(&builds).Error; err != nil {
		t.Fatal(err)
	}
	synchronize(t, reporter)
	if len(received) != 100 {
		t.Fatal("first page missing", len(received))
	}
	synchronize(t, reporter)
	if len(received) != 105 || received[0].Context == received[1].Context || received[1].Context == received[2].Context {
		t.Fatal("pages or environment contexts overlap")
	}
	if err := db.Model(&project).Update("repo_url", "https://untrusted.example/team/repo.git").Error; err != nil {
		t.Fatal(err)
	}
	synchronize(t, reporter)
	synchronize(t, reporter)
	if len(received) != 105 {
		t.Fatal("untrusted repository caused HTTP delivery")
	}
	if err := db.Exec("DROP TABLE gitea_deliveries").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&project).Update("repo_url", reporter.settings.URL+"/team/repo.git").Error; err != nil {
		t.Fatal(err)
	}
	if reporter.sync(context.Background()) == nil {
		t.Fatal("database failure ignored")
	}
}
