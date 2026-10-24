//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/wait"

	"gitea-builder/internal/config"
	"gitea-builder/internal/gitea"
	"gitea-builder/internal/queue"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func TestRealGiteaCommitStatuses(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: "gitea/gitea:1.23.1", ExposedPorts: []string{"3000/tcp"},
			Env:        map[string]string{"GITEA__database__DB_TYPE": "sqlite3", "GITEA__security__INSTALL_LOCK": "true", "GITEA__server__ROOT_URL": "http://localhost:3000/", "GITEA__server__DISABLE_SSH": "true", "GITEA__service__DISABLE_REGISTRATION": "true"},
			WaitingFor: wait.ForHTTP("/api/v1/version").WithPort("3000/tcp").WithStartupTimeout(2 * time.Minute),
		}, Started: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer container.Terminate(context.Background())
	code, output, err := container.Exec(ctx, []string{"gitea", "admin", "user", "create", "--username", "ci", "--password", "Fixture-only-password-42", "--email", "ci@example.test", "--admin", "--must-change-password=false", "--config", "/data/gitea/conf/app.ini"}, tcexec.WithUser("git"))
	if output != nil {
		_, _ = io.Copy(io.Discard, output)
	}
	if err != nil || code != 0 {
		t.Fatal("cannot create isolated Gitea fixture user")
	}
	host, err := container.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	port, err := container.MappedPort(ctx, "3000/tcp")
	if err != nil {
		t.Fatal(err)
	}
	baseURL := fmt.Sprintf("http://%s:%s", host, port.Port())
	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	call := func(method, path string, body any, expected int, target any) {
		t.Helper()
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequestWithContext(ctx, method, baseURL+"/api/v1"+path, bytes.NewReader(encoded))
		if err != nil {
			t.Fatal(err)
		}
		request.SetBasicAuth("ci", "Fixture-only-password-42")
		request.Header.Set("Content-Type", "application/json")
		response, err := client.Do(request)
		if err != nil {
			t.Fatal("Gitea fixture request failed")
		}
		defer response.Body.Close()
		if response.StatusCode != expected {
			t.Fatalf("Gitea fixture %s %s: HTTP %d, expected %d", method, path, response.StatusCode, expected)
		}
		if target != nil {
			if err := json.NewDecoder(response.Body).Decode(target); err != nil {
				t.Fatal("invalid fixture response")
			}
		}
	}
	var token struct {
		SHA1 string `json:"sha1"`
	}
	call("POST", "/users/ci/tokens", map[string]any{"name": "builder-fixture", "scopes": []string{"write:repository"}}, 201, &token)
	call("POST", "/user/repos", map[string]any{"name": "repo", "auto_init": true, "default_branch": "main", "private": true}, 201, nil)
	var commit struct {
		SHA string `json:"sha"`
	}
	call("GET", "/repos/ci/repo/git/commits/main", nil, 200, &commit)
	if commit.SHA == "" || token.SHA1 == "" {
		t.Fatal("fixture did not create commit/token")
	}
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	if err := db.Model(&project).Update("repo_url", baseURL+"/ci/repo.git").Error; err != nil {
		t.Fatal(err)
	}
	buildQueue := queue.New(db, nil, 1, time.Minute, "parallel")
	build, _, err := buildQueue.Enqueue(storage.Build{ProjectID: project.ID, CommitSHA: commit.SHA}, false)
	if err != nil {
		t.Fatal(err)
	}
	settings := config.Gitea{Enabled: true, URL: baseURL, BuilderURL: "https://builder.example", Token: token.SHA1, Repositories: []string{"ci/repo"}}
	if err := settings.Validate(); err != nil {
		t.Fatal(err)
	}
	startReporter := func() func() {
		workerContext, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); gitea.New(db, settings).Run(workerContext) }()
		return func() { stop(); <-done }
	}
	stopReporter := startReporter()
	defer func() { stopReporter() }()
	awaitStatus := func(buildID uint, state string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		var statuses []struct {
			ID          int64  `json:"id"`
			State       string `json:"status"`
			Context     string `json:"context"`
			TargetURL   string `json:"target_url"`
			Description string `json:"description"`
		}
		for time.Now().Before(deadline) {
			call("GET", "/repos/ci/repo/statuses/"+commit.SHA+"?sort=highestindex", nil, 200, &statuses)
			// Порядок исторических записей в Gitea зависит от версии; выбираем последнюю по ID.
			latest := 0
			for index := range statuses {
				if statuses[index].ID > statuses[latest].ID {
					latest = index
				}
			}
			if len(statuses) > 0 && statuses[latest].State == state && statuses[latest].TargetURL == fmt.Sprintf("https://builder.example/builds/%d", buildID) && statuses[latest].Context == fmt.Sprintf("gitea-builder/project-%d", project.ID) {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		var deliveries []storage.GiteaDelivery
		db.Find(&deliveries)
		t.Logf("Safe fixture statuses: %+v; checkpoints: %+v", statuses, deliveries)
		t.Fatalf("Gitea did not receive %s for build %d", state, buildID)
	}
	awaitStatus(build.ID, "pending")
	if err := buildQueue.Cancel(build.ID, "user request"); err != nil {
		t.Fatal(err)
	}
	awaitStatus(build.ID, "error")
	stopReporter()
	build, _, err = buildQueue.Enqueue(build, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&build).Update("status", "success").Error; err != nil {
		t.Fatal(err)
	}
	// Состояние меняется при остановленном worker и доставляется новым экземпляром после старта.
	stopReporter = startReporter()
	awaitStatus(build.ID, "success")
}
