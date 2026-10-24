package api

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"gitea-builder/internal/storage"
)

func TestBuildMetrics(t *testing.T) {
	serverAPI, handler, project, _ := fixture(t)
	started := time.Now().UTC().Truncate(time.Second)
	for _, entry := range []struct {
		status   string
		duration time.Duration
		finished bool
	}{
		{status: "pending"},
		{status: "running"},
		{status: "cancel_requested"},
		{status: "success", duration: 2 * time.Second, finished: true},
		{status: "failed", duration: 8 * time.Second, finished: true},
		{status: "cancelled", duration: -time.Second, finished: true},
	} {
		build := storage.Build{ProjectID: project.ID, Status: entry.status}
		if entry.finished {
			finished := started.Add(entry.duration)
			build.StartedAt, build.FinishedAt = &started, &finished
		}
		if err := serverAPI.DB.Create(&build).Error; err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"queued", "running", entry.status} {
			if err := serverAPI.DB.Create(&storage.BuildEvent{BuildID: build.ID, EventType: kind}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	response := req(handler, http.MethodGet, "/metrics", "", "")
	if response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body.String())
	}
	for _, expected := range []string{
		`# TYPE builds_total counter`,
		`builds_total{status="pending"} 6`,
		`builds_total{status="running"} 7`,
		`builds_total{status="cancel_requested"} 1`,
		`builds_total{status="success"} 1`,
		`builds_total{status="failed"} 1`,
		`builds_total{status="cancelled"} 1`,
		`queue_length 1`, `active_workers 2`,
		`build_duration_seconds_bucket{le="1"} 1`,
		`build_duration_seconds_bucket{le="5"} 2`,
		`build_duration_seconds_bucket{le="10"} 3`,
		`build_duration_seconds_bucket{le="+Inf"} 3`,
		`build_duration_seconds_count 3`, `build_duration_seconds_sum 10`,
	} {
		if !strings.Contains(response.Body.String(), expected+"\n") {
			t.Errorf("missing metric %q", expected)
		}
	}
	for _, name := range []string{"go_goroutines ", "process_start_time_seconds "} {
		if !strings.Contains(response.Body.String(), name) {
			t.Errorf("missing runtime metric %q", name)
		}
	}
	// Новый реестр восстанавливает историю сборок из той же БД.
	restarted := req(serverAPI.Router(nil), http.MethodGet, "/metrics", "", "")
	for _, expected := range []string{"builds_total{status=\"pending\"} 6\n", "build_duration_seconds_sum 10\n"} {
		if restarted.Code != http.StatusOK || !strings.Contains(restarted.Body.String(), expected) {
			t.Errorf("persisted metric lost after registry restart: %q", expected)
		}
	}
}

func TestMetricsEmptyDatabaseAndConcurrentScrapes(t *testing.T) {
	_, handler, _, _ := fixture(t)
	var requests sync.WaitGroup
	for range 5 {
		requests.Go(func() {
			response := req(handler, http.MethodGet, "/metrics", "", "")
			if response.Code != http.StatusOK {
				t.Errorf("scrape status %d", response.Code)
				return
			}
			for _, expected := range []string{
				"queue_length 0\n", "active_workers 0\n", "build_duration_seconds_count 0\n",
				"builds_total{status=\"pending\"} 0\n", "webhook_requests_total{result=\"accepted\"} 0\n",
			} {
				if !strings.Contains(response.Body.String(), expected) {
					t.Errorf("missing empty metric %q", expected)
				}
			}
		})
	}
	requests.Wait()
}

func TestMetricsDatabaseFailure(t *testing.T) {
	for _, table := range []string{"build_events", "builds"} {
		t.Run(table, func(t *testing.T) {
			serverAPI, handler, _, _ := fixture(t)
			// Изолированная БД имитирует недоступную таблицу без изменения рабочих данных.
			if err := serverAPI.DB.Migrator().DropTable(table); err != nil {
				t.Fatal(err)
			}
			response := req(handler, http.MethodGet, "/metrics", "", "")
			if response.Code != http.StatusInternalServerError {
				t.Fatal(response.Code, response.Body.String())
			}
			if strings.Contains(response.Body.String(), "no such table") || strings.Contains(response.Body.String(), "queue_length 0") {
				t.Fatal("database failure leaked details or returned false metrics")
			}
		})
	}
}

func TestHTTPMetricsUseBoundedLabels(t *testing.T) {
	_, handler, _, _ := fixture(t)
	router := handler.(*gin.Engine)
	router.GET("/panic", func(*gin.Context) { panic("test panic") })
	for _, path := range []string{"/api/builds/123?token=private-secret", "/api/builds/456?token=other-secret"} {
		if response := req(handler, http.MethodGet, path, "", ""); response.Code != http.StatusUnauthorized {
			t.Fatal(response.Code)
		}
	}
	req(handler, http.MethodGet, "/missing/private-path", "", "")
	req(handler, "CUSTOM-SECRET", "/other-private-path", "", "")
	req(handler, http.MethodGet, "/panic", "", "")
	req(handler, http.MethodGet, "/healthz", "", "")
	response := req(handler, http.MethodGet, "/metrics", "", "")
	for _, expected := range []string{
		`http_requests_total{method="GET",route="/api/builds/:id",status="401"} 2`,
		`http_requests_total{method="GET",route="unmatched",status="404"} 1`,
		`http_requests_total{method="OTHER",route="unmatched",status="404"} 1`,
		`http_requests_total{method="GET",route="/panic",status="500"} 1`,
		`http_requests_total{method="GET",route="/healthz",status="200"} 1`,
		`http_request_duration_seconds_count{method="GET",route="/api/builds/:id"} 2`,
	} {
		if !strings.Contains(response.Body.String(), expected+"\n") {
			t.Errorf("missing HTTP metric %q", expected)
		}
	}
	for _, forbidden := range []string{"private-secret", "other-secret", "private-path", "CUSTOM-SECRET", `route="/metrics"`, "/api/builds/123", "/api/builds/456"} {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Errorf("unbounded or sensitive metric label %q", forbidden)
		}
	}
}
