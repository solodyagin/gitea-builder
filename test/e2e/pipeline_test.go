//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/wait"
	"golang.org/x/crypto/ssh"
	"gorm.io/gorm"

	"gitea-builder/internal/api"
	"gitea-builder/internal/builder"
	"gitea-builder/internal/config"
	"gitea-builder/internal/notifications"
	"gitea-builder/internal/queue"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func TestWebhookDockerSSH(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	docker, e := client.New(client.FromEnv)
	if e != nil {
		t.Fatal(e)
	}
	defer docker.Close()
	if _, e = docker.Ping(ctx, client.PingOptions{}); e != nil {
		t.Fatalf("Docker is required for explicit e2e tests: %v", e)
	}
	networkName := fmt.Sprintf("gb-e2e-%d", time.Now().UnixNano())
	netw, e := docker.NetworkCreate(ctx, networkName, client.NetworkCreateOptions{})
	if e != nil {
		t.Fatal(e)
	}
	defer docker.NetworkRemove(context.Background(), netw.ID, client.NetworkRemoveOptions{})
	root := t.TempDir()
	src := filepath.Join(root, "repo")
	os.MkdirAll(src, 0o755)
	run := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = src
		out, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("git %v: %s: %v", args, out, e)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-b", "main")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "E2E")
	os.WriteFile(filepath.Join(src, "main.c"), []byte(`#include <unistd.h>
#include <string.h>
#include <sys/socket.h>
#include <netinet/in.h>
int main(int argc, char **argv) {
    int port = strstr(argv[0], "3001") ? 3001 : strstr(argv[0], "3002") ? 3002 : 0;
    if (!port) { for (;;) sleep(1); }
    int fd = socket(AF_INET, SOCK_STREAM, 0), yes = 1;
    setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &yes, sizeof(yes));
    struct sockaddr_in addr = { .sin_family = AF_INET, .sin_port = htons(port), .sin_addr.s_addr = htonl(INADDR_LOOPBACK) };
    if (bind(fd, (struct sockaddr *)&addr, sizeof(addr)) || listen(fd, 16)) return 1;
    for (;;) { int conn = accept(fd, 0, 0); if (conn >= 0) close(conn); }
}
`), 0o644)
	os.WriteFile(filepath.Join(src, "Makefile"), []byte("all:\n\tgcc main.c -o myapp\nclean:\n\trm -f myapp\n"), 0o644)
	run("add", ".")
	run("commit", "-m", "E2E pipeline")
	sha := run("rev-parse", "HEAD")
	run("update-server-info")
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(key)
	block, _ := ssh.MarshalPrivateKey(key, "test")
	keyPath := filepath.Join(root, "key")
	os.WriteFile(keyPath, pem.EncodeToMemory(block), 0o600)
	authKey := filepath.Join(root, "authorized_keys")
	os.WriteFile(authKey, ssh.MarshalAuthorizedKey(signer.PublicKey()), 0o600)
	container, e := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{ContainerRequest: testcontainers.ContainerRequest{FromDockerfile: testcontainers.FromDockerfile{Context: "fixture", Dockerfile: "Dockerfile"}, ExposedPorts: []string{"22/tcp", "8080/tcp"}, Networks: []string{networkName}, NetworkAliases: map[string][]string{networkName: {"deploy-target"}}, Files: []testcontainers.ContainerFile{{HostFilePath: authKey, ContainerFilePath: "/root/.ssh/authorized_keys", FileMode: 0o600}}, Mounts: testcontainers.Mounts(testcontainers.BindMount(src, testcontainers.ContainerMountTarget("/repo"))), WaitingFor: wait.ForListeningPort("22/tcp")}, Started: true})
	if e != nil {
		t.Fatal(e)
	}
	defer container.Terminate(context.Background())
	host, e := container.Host(ctx)
	if e != nil {
		t.Fatal(e)
	}
	port, e := container.MappedPort(ctx, "22/tcp")
	if e != nil {
		t.Fatal(e)
	}
	db := testutil.DB(t)
	c := new(config.Config)
	c.SecretKey = bytes.Repeat([]byte{3}, 32)
	c.Server.JWTSecret = strings.Repeat("test", 10)
	c.Server.AccessTTL = time.Minute
	c.Server.RefreshTTL = time.Hour
	c.Queue.MaxConcurrent = 1
	c.Builder.DockerHost = docker.DaemonHost()
	c.Builder.Image = os.Getenv("BUILDER_IMAGE")
	if c.Builder.Image == "" {
		c.Builder.Image = "gitea-builder:2026-11-26.1"
	}
	c.Builder.ContainerUser = "root"
	c.Builder.Network = networkName
	c.Builder.EnableCache = true
	c.Builder.ArtifactsDir = filepath.Join(root, "artifacts")
	c.Logging.Dir = filepath.Join(root, "logs")
	c.Deployer.SSHKeyPath = keyPath
	c.Deployer.StrictHostKey = false
	p := storage.Project{Name: "e2e", RepoURL: "http://deploy-target:8080/cgi-bin/git/.git", TargetBranch: "main", BuildCommand: "make clean && make all", ArtifactGlob: "myapp", DeployHost: host, DeployPort: int(port.Num()), DeployUser: "root", DeployPath: "/deploy", ServiceName: "myapp", Rootless: true}
	p.GitCredentials, e = storage.SealGitCredentials(c.SecretKey, p.RepoURL, "fixture-user", "fixture-private-token")
	if e != nil {
		t.Fatal(e)
	}
	// Build code must never inherit the clone container's private tmpfs or credentials in .git/config.
	p.BuildCommand = "test ! -e /tmp/gb-git && ! grep -q 'fixture-private-token\\|fixture-user' /src/.git/config && make clean && make all"
	p.WebhookSecret, _ = storage.Encrypt(c.SecretKey, "e2e-secret")
	if e = db.Create(&p).Error; e != nil {
		t.Fatal(e)
	}
	runner, e := builder.New(db, c)
	if e != nil {
		t.Fatal(e)
	}
	defer runner.Client.Close()
	const notificationSecret = "fixture-notification-signing-secret-42"
	notificationPayloads := make(chan notifications.Payload, 64)
	notificationReceiver := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil || request.Header.Get("X-GB-Signature") != notifications.Signature(notificationSecret, request.Header.Get("X-GB-Timestamp"), string(body)) {
			t.Error("notification signature mismatch")
			writer.WriteHeader(403)
			return
		}
		var payload notifications.Payload
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Error("invalid notification payload")
			writer.WriteHeader(400)
			return
		}
		notificationPayloads <- payload
		writer.WriteHeader(204)
	}))
	defer notificationReceiver.Close()
	c.Notifications = config.Notifications{Enabled: true, BuilderURL: "https://builder.example", Channels: []config.NotificationChannel{{Name: "fixture", URL: notificationReceiver.URL, Secret: notificationSecret}}}
	for _, environment := range []string{"", "staging", "production"} {
		if err := db.Create(&storage.NotificationRule{ProjectID: p.ID, Environment: environment, Channel: "fixture", Enabled: true, Events: []string{"build.failed", "build.recovered", "release.promoted", "release.rolled_back"}}).Error; err != nil {
			t.Fatal(err)
		}
	}
	notificationContext, stopNotifications := context.WithCancel(ctx)
	notificationDone := make(chan struct{})
	go func() { defer close(notificationDone); notifications.New(db, c.Notifications).Run(notificationContext) }()
	defer func() { stopNotifications(); <-notificationDone }()
	q := queue.New(db, runner, 1, 10*time.Minute, "replace")
	a := api.New(db, c, q, runner.Ping)
	q.Start()
	defer q.Shutdown(ctx)
	// Missing and incorrect credentials must fail before executing repository code.
	validCredentials := p.GitCredentials
	incorrectCredentials, err := storage.SealGitCredentials(c.SecretKey, p.RepoURL, "fixture-user", "incorrect-fixture-token")
	if err != nil {
		t.Fatal(err)
	}
	for _, credentials := range []string{"", incorrectCredentials} {
		if err := db.Model(&p).Update("git_credentials", credentials).Error; err != nil {
			t.Fatal(err)
		}
		rejected, _, err := q.Enqueue(storage.Build{ProjectID: p.ID, Ref: "refs/heads/main", TriggeredBy: "git-auth-e2e"}, true)
		if err != nil {
			t.Fatal(err)
		}
		waitReleaseBuild(t, ctx, db, rejected.ID, "failed")
		var buildStep storage.Step
		if err := db.Where("build_id = ? AND name = ?", rejected.ID, "build").First(&buildStep).Error; err != nil || buildStep.StartedAt != nil {
			t.Fatal("repository code ran after failed authentication", err)
		}
	}
	if err := db.Model(&p).Update("git_credentials", validCredentials).Error; err != nil {
		t.Fatal(err)
	}
	handler := a.Router(nil)
	body := fmt.Sprintf(`{"ref":"refs/heads/main","after":"%s"}`, sha)
	mac := hmac.New(sha256.New, []byte("e2e-secret"))
	mac.Write([]byte(body))
	r := httptest.NewRequest("POST", fmt.Sprintf("/api/webhook/%d", p.ID), strings.NewReader(body))
	r.Header.Set("X-Gitea-Event", "push")
	r.Header.Set("X-Gitea-Signature", hex.EncodeToString(mac.Sum(nil)))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusAccepted {
		t.Fatal(w.Body.String())
	}
	var result struct {
		ID uint `json:"build_id"`
	}
	json.Unmarshal(w.Body.Bytes(), &result)
	for {
		var b storage.Build
		db.First(&b, result.ID)
		if storage.Terminal(b.Status) {
			if b.Status != "success" {
				var steps []storage.Step
				db.Where("build_id = ?", b.ID).Find(&steps)
				for _, step := range steps {
					if raw, err := os.ReadFile(step.LogFilePath); err == nil {
						t.Logf("%s: %s", step.Name, raw)
					}
				}
				t.Fatalf("pipeline %s: %s", b.Status, b.CancelReason)
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(300 * time.Millisecond):
		}
	}
	if _, e = os.Stat(filepath.Join(c.Builder.ArtifactsDir, fmt.Sprint(result.ID), "myapp")); e != nil {
		t.Fatal(e)
	}
	// No private Git output may survive in files or database tails.
	var privateSteps []storage.Step
	if err := db.Find(&privateSteps).Error; err != nil {
		t.Fatal(err)
	}
	for _, step := range privateSteps {
		content, err := os.ReadFile(step.LogFilePath)
		if err != nil && step.LogFilePath != "" {
			t.Fatal(err)
		}
		if strings.Contains(string(content)+step.Tail, "fixture-private-token") || strings.Contains(string(content)+step.Tail, "incorrect-fixture-token") {
			t.Fatal("Git credentials leaked into build logs")
		}
	}
	// Deploy the same build to two independently named executables with real HAProxy CLI calls.
	code, hostKeyReader, err := container.Exec(ctx, []string{"cat", "/etc/ssh/ssh_host_ed25519_key.pub"}, tcexec.Multiplexed())
	if err != nil || code != 0 {
		t.Fatal("read SSH host key", err)
	}
	hostKey, err := io.ReadAll(hostKeyReader)
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := storage.Encrypt(c.SecretKey, string(pem.EncodeToMemory(block)))
	if err != nil {
		t.Fatal(err)
	}
	server := storage.DeployServer{Name: "rolling", Kind: "ssh", Host: host, Port: int(port.Num()), User: "root", SSHKey: encrypted, HostKey: strings.TrimSpace(string(hostKey))}
	if err = db.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	// Второй независимый HAProxy использует другой listener и Runtime API socket.
	code, _, err = container.Exec(ctx, []string{"sh", "-ec", "sed -e 's@/run/haproxy/admin.sock@/run/haproxy/second.sock@' -e 's/127.0.0.1:9090/127.0.0.1:9091/' /etc/haproxy/haproxy.cfg > /tmp/haproxy-second.cfg; haproxy -f /tmp/haproxy-second.cfg -D"})
	if err != nil || code != 0 {
		t.Fatal("start second HAProxy", code, err)
	}
	targets := []storage.DeployTarget{}
	for i, name := range []string{"one", "two"} {
		targets = append(targets, storage.DeployTarget{ServerID: server.ID, Artifact: "myapp", DeployPath: fmt.Sprintf("/deploy/myapp-%d", 3001+i), ServiceName: fmt.Sprintf("myapp@%d.service", 3001+i), Rootless: true, HAProxyTargets: []storage.HAProxyTarget{{ServerID: server.ID, Socket: "/run/haproxy/admin.sock", Backend: "apps", Server: name}, {ServerID: server.ID, Socket: "/run/haproxy/second.sock", Backend: "apps", Server: name}}})
	}
	p.DeployTargets = targets
	if err = db.Save(&p).Error; err != nil {
		t.Fatal(err)
	}
	rolling, _, err := q.Enqueue(storage.Build{ProjectID: p.ID, CommitSHA: sha, Ref: "main", TriggeredBy: "rolling-e2e"}, true)
	if err != nil {
		t.Fatal(err)
	}
	for {
		var current storage.Build
		db.First(&current, rolling.ID)
		if storage.Terminal(current.Status) {
			if current.Status != "success" {
				var steps []storage.Step
				db.Where("build_id = ?", rolling.ID).Find(&steps)
				for _, step := range steps {
					if raw, err := os.ReadFile(step.LogFilePath); err == nil {
						t.Logf("%s: %s", step.Name, raw)
					}
				}
				t.Fatalf("rolling pipeline: %s %s", current.Status, current.CancelReason)
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(300 * time.Millisecond):
		}
	}
	code, _, err = container.Exec(ctx, []string{"sh", "-ec", "cmp /deploy/myapp /deploy/myapp-3001 && cmp /deploy/myapp /deploy/myapp-3002 && kill -0 $(cat /tmp/app-3001.pid) && kill -0 $(cat /tmp/app-3002.pid)"})
	if err != nil || code != 0 {
		t.Fatal("rolling executables or services missing", code, err)
	}
	var deployStep storage.Step
	db.Where("build_id = ? AND name = ?", rolling.ID, "deploy").First(&deployStep)
	logData, err := os.ReadFile(deployStep.LogFilePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"apps/one → maint", "apps/one → ready", "apps/two → maint", "apps/two → ready"} {
		if strings.Count(string(logData), event) != 2 {
			t.Fatalf("both proxies must switch %q: %s", event, logData)
		}
	}
	ordered := []string{"Target 1/2", "apps/one → maint", "apps/one → ready", "Target 2/2", "apps/two → maint", "apps/two → ready"}
	remaining := string(logData)
	for _, part := range ordered {
		index := strings.Index(remaining, part)
		if index < 0 {
			t.Fatalf("missing ordered event %q: %s", part, logData)
		}
		remaining = remaining[index+len(part):]
	}
	// Откат использует готовые артефакты: намеренно неработающая команда сборки не должна запускаться.
	var successfulRelease storage.Release
	if err := db.Where("build_id = ?", rolling.ID).First(&successfulRelease).Error; err != nil {
		t.Fatal(err)
	}
	p.BuildCommand = "exit 77"
	if err := db.Save(&p).Error; err != nil {
		t.Fatal(err)
	}
	rollback, _, err := q.Enqueue(storage.Build{ProjectID: p.ID, CommitSHA: sha, Ref: "main", SourceReleaseID: &successfulRelease.ID, TriggeredBy: "rollback"}, true)
	if err != nil {
		t.Fatal(err)
	}
	waitReleaseBuild(t, ctx, db, rollback.ID, "success")
	var skipped int64
	db.Model(&storage.Step{}).Where("build_id = ? AND status = ?", rollback.ID, "skipped").Count(&skipped)
	if skipped != 7 {
		t.Fatal("rollback did not skip compilation", skipped)
	}

	// Реальная HTTP-проверка отвергает новый файл и принимает прежний после восстановления через SFTP.
	code, _, err = container.Exec(ctx, []string{"sh", "-ec", "cp /deploy/myapp-3001 /tmp/previous-release; printf restored > /tmp/command-state"})
	if err != nil || code != 0 {
		t.Fatal("save previous binary", err, code)
	}
	healthServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		code, _, err := container.Exec(request.Context(), []string{"cmp", "/deploy/myapp-3001", "/tmp/previous-release"})
		if err != nil || code != 0 {
			writer.WriteHeader(503)
			return
		}
		writer.WriteHeader(200)
	}))
	defer healthServer.Close()
	p.AutoRollback = true
	p.DeployTargets = append([]storage.DeployTarget(nil), p.DeployTargets...)
	p.BuildCommand = "make clean && make all && printf release-v2 >> myapp"
	p.DeployTargets[0].HealthCheck = &storage.HealthCheck{URL: healthServer.URL, ExpectedStatus: 200, TimeoutSeconds: 2, Successes: 1}
	// Подготовка меняет внешнее состояние; компенсация должна видеть новый файл до восстановления.
	p.DeployTargets[0].PreStartCommand = "if cmp -s myapp-3001 /tmp/previous-release; then exit 1; fi\nprintf prepared > /tmp/command-state"
	p.DeployTargets[0].RollbackCommand = `test "$(cat /tmp/command-state)" = prepared
if cmp -s myapp-3001 /tmp/previous-release; then exit 1; fi
printf restored > /tmp/command-state`
	p.DeployTargets[0].CommandTimeoutSeconds = 30
	if err := db.Save(&p).Error; err != nil {
		t.Fatal(err)
	}
	rejected, _, err := q.Enqueue(storage.Build{ProjectID: p.ID, CommitSHA: sha, Ref: "main", TriggeredBy: "rollback-health-e2e"}, true)
	if err != nil {
		t.Fatal(err)
	}
	waitReleaseBuild(t, ctx, db, rejected.ID, "failed")
	var failedRelease storage.Release
	if err := db.Where("build_id = ?", rejected.ID).First(&failedRelease).Error; err != nil {
		t.Fatal(err)
	}
	if failedRelease.Status != "failed" || failedRelease.Targets[0].Status != "rolled_back" || failedRelease.Targets[1].Status != "pending" {
		t.Fatal("incorrect rollback state", failedRelease)
	}
	code, _, err = container.Exec(ctx, []string{"sh", "-ec", `cmp /deploy/myapp-3001 /tmp/previous-release && cmp /deploy/myapp-3002 /tmp/previous-release && kill -0 $(cat /tmp/app-3001.pid) && test "$(cat /tmp/command-state)" = restored`})
	if err != nil || code != 0 {
		t.Fatal("previous binary or running service was not restored", code, err)
	}

	// A real running build must remove its containers when cancelled.
	if e = db.Model(&p).Update("build_command", "echo cancellation-test; sleep 600").Error; e != nil {
		t.Fatal(e)
	}
	next, _, e := q.Enqueue(storage.Build{ProjectID: p.ID, CommitSHA: sha, Ref: "main", Priority: "normal", TriggeredBy: "test"}, true)
	if e != nil {
		t.Fatal(e)
	}
	for {
		var step storage.Step
		db.Where("build_id = ? AND name = ?", next.ID, "build").First(&step)
		if step.Status == "running" {
			break
		}
		var b storage.Build
		db.First(&b, next.ID)
		if storage.Terminal(b.Status) {
			t.Fatalf("second build stopped before cancellation: %s", b.CancelReason)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	active, e := docker.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", "gitea-builder=true")})
	if e != nil {
		t.Fatal(e)
	}
	if len(active.Items) == 0 {
		t.Fatal("expected a running build container")
	}
	if e = q.Cancel(next.ID, "e2e cancellation"); e != nil {
		t.Fatal(e)
	}
	for {
		var b storage.Build
		db.First(&b, next.ID)
		if b.Status == "cancelled" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	for _, v := range active.Items {
		if _, e = docker.ContainerInspect(ctx, v.ID, client.ContainerInspectOptions{}); !errdefs.IsNotFound(e) {
			t.Fatalf("cancelled container still exists: %s (%v)", v.ID, e)
		}
	}
	// Окружения используют разные SSH-цели; production получает проверенный staging-артефакт без Git/Docker build.
	stageCheck := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) { writer.WriteHeader(200) }))
	defer stageCheck.Close()
	productionCheck := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) { writer.WriteHeader(204) }))
	defer productionCheck.Close()
	p.BuildCommand = "make clean && make all"
	p.Environments = &storage.Environments{
		Staging:    storage.EnvironmentConfig{DeployTargets: []storage.DeployTarget{targets[0]}, HealthCheck: &storage.HealthCheck{URL: stageCheck.URL, ExpectedStatus: 200, TimeoutSeconds: 5, Successes: 1}},
		Production: storage.EnvironmentConfig{DeployTargets: []storage.DeployTarget{targets[1]}, HealthCheck: &storage.HealthCheck{URL: productionCheck.URL, ExpectedStatus: 204, TimeoutSeconds: 5, Successes: 1}, AutoRollback: true},
	}
	if err := db.Save(&p).Error; err != nil {
		t.Fatal(err)
	}
	staged, _, err := q.Enqueue(storage.Build{ProjectID: p.ID, CommitSHA: sha, Ref: "main", TriggeredBy: "staging-e2e"}, true)
	if err != nil || staged.Environment != "staging" {
		t.Fatal("default staging environment", err)
	}
	waitReleaseBuild(t, ctx, db, staged.ID, "success")
	var stageRelease storage.Release
	if err := db.Where("build_id = ?", staged.ID).First(&stageRelease).Error; err != nil {
		t.Fatal(err)
	}
	if stageRelease.Environment != "staging" || len(stageRelease.Targets) != 1 || stageRelease.Targets[0].DeployPath != targets[0].DeployPath {
		t.Fatal("incorrect staging release")
	}
	if err := db.Model(&p).Updates(map[string]any{"build_command": "exit 77", "git_credentials": "unavailable-after-staging"}).Error; err != nil {
		t.Fatal(err)
	}
	admin := storage.User{Username: "environment-admin", Role: "admin"}
	if err := db.Create(&admin).Error; err != nil {
		t.Fatal(err)
	}
	access, err := a.Auth.Issue(admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	launchRelease := func(releaseID uint, operation string) uint {
		request := httptest.NewRequest("POST", fmt.Sprintf("/api/releases/%d/%s", releaseID, operation), nil)
		request.Header.Set("Authorization", "Bearer "+access.Access)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != 202 {
			t.Fatal("environment operation rejected", response.Code, response.Body.String())
		}
		var result struct {
			BuildID uint `json:"build_id"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		waitReleaseBuild(t, ctx, db, result.BuildID, "success")
		return result.BuildID
	}
	promotedID := launchRelease(stageRelease.ID, "promote")
	var productionRelease storage.Release
	if err := db.Where("build_id = ?", promotedID).First(&productionRelease).Error; err != nil {
		t.Fatal(err)
	}
	if productionRelease.Environment != "production" || productionRelease.ArtifactBuildID != stageRelease.ArtifactBuildID || productionRelease.Artifacts[0].SHA256 != stageRelease.Artifacts[0].SHA256 || len(productionRelease.Targets) != 1 || productionRelease.Targets[0].DeployPath != targets[1].DeployPath {
		t.Fatal("promotion did not reuse staging artifacts for production")
	}
	code, _, err = container.Exec(ctx, []string{"sh", "-ec", "cmp /deploy/myapp-3001 /deploy/myapp-3002 && kill -0 $(cat /tmp/app-3002.pid)"})
	if err != nil || code != 0 {
		t.Fatal("production artifact or process differs from staging", code, err)
	}
	productionRollbackID := launchRelease(productionRelease.ID, "rollback")
	for _, operation := range []struct {
		action  string
		buildID uint
	}{{"release.promote", promotedID}, {"release.rollback", productionRollbackID}} {
		var event storage.AuditEvent
		if err := db.Where("action = ? AND build_id = ?", operation.action, operation.buildID).First(&event).Error; err != nil {
			t.Fatal("production API action not audited", err)
		}
		if event.Environment != "production" || event.UserID == nil || *event.UserID != admin.ID || event.ProjectID == nil || *event.ProjectID != p.ID || event.StatusCode != 202 || event.RequestID == "" {
			t.Fatal("production audit context incorrect")
		}
	}
	// Реальный журнал очереди должен доставить failure/recovery и оба production-события с корректными ID.
	wantedNotifications := map[string]uint{"build.failed": 0, "build.recovered": 0, "release.promoted": promotedID, "release.rolled_back": productionRollbackID}
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	for len(wantedNotifications) > 0 {
		select {
		case payload := <-notificationPayloads:
			if buildID, wanted := wantedNotifications[payload.Event]; wanted {
				if payload.BuildID == nil || (buildID != 0 && *payload.BuildID != buildID) || payload.ProjectID != p.ID || payload.DeliveryID == "" {
					t.Fatal("notification context incorrect")
				}
				delete(wantedNotifications, payload.Event)
			}
		case <-deadline.C:
			t.Fatal("missing real pipeline notifications", wantedNotifications)
		}
	}
	var webhookAudit storage.AuditEvent
	if err := db.Where("action = ? AND build_id = ?", "build.webhook", result.ID).First(&webhookAudit).Error; err != nil || webhookAudit.ActorType != "webhook" || webhookAudit.UserID != nil {
		t.Fatal("webhook action not audited", err)
	}
}

// waitReleaseBuild ожидает результат изолированной E2E-сборки и показывает логи при неожиданном статусе.
func waitReleaseBuild(t *testing.T, ctx context.Context, db *gorm.DB, buildID uint, expected string) {
	t.Helper()
	for {
		var build storage.Build
		if err := db.First(&build, buildID).Error; err != nil {
			t.Fatal(err)
		}
		if storage.Terminal(build.Status) {
			if build.Status != expected {
				var steps []storage.Step
				db.Where("build_id = ?", buildID).Find(&steps)
				for _, step := range steps {
					if raw, err := os.ReadFile(step.LogFilePath); err == nil {
						t.Logf("%s: %s", step.Name, raw)
					}
				}
				t.Fatalf("build %d: expected %s, got %s: %s", buildID, expected, build.Status, build.CancelReason)
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
}
