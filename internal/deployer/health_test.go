package deployer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"gitea-builder/internal/storage"
)

func TestApplicationHealthCheck(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	}))
	defer server.Close()
	check := &storage.HealthCheck{URL: server.URL, ExpectedStatus: 204, TimeoutSeconds: 5, Successes: 2}
	if err := CheckHealth(context.Background(), check); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatal("consecutive successes not enforced", calls.Load())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if CheckHealth(ctx, check) == nil || time.Since(start) > time.Second {
		t.Fatal("cancellation ignored")
	}
	if CheckHealth(context.Background(), nil) != nil {
		t.Fatal("optional health check")
	}
	check.URL = "http://secret:password@example.org/health"
	if CheckHealth(context.Background(), check) == nil {
		t.Fatal("credentials accepted")
	}
}

func TestApplicationHealthRedirectAndTimeout(t *testing.T) {
	var redirected atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/private" {
			redirected.Store(true)
			return
		}
		http.Redirect(w, r, "/private", http.StatusFound)
	}))
	defer server.Close()
	check := &storage.HealthCheck{URL: server.URL, ExpectedStatus: 200, TimeoutSeconds: 1, Successes: 1}
	if CheckHealth(context.Background(), check) == nil || redirected.Load() {
		t.Fatal("redirect followed or timeout ignored")
	}
}
