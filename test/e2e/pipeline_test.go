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
	"github.com/testcontainers/testcontainers-go/wait"
	"golang.org/x/crypto/ssh"

	"gitea-builder/internal/api"
	"gitea-builder/internal/builder"
	"gitea-builder/internal/config"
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
	os.WriteFile(filepath.Join(src, "main.c"), []byte("#include <unistd.h>\nint main(void){for(;;)sleep(1);}\n"), 0o644)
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
	c.Builder.Image = "ubuntu:22.04"
	c.Builder.ContainerUser = "root"
	c.Builder.Network = networkName
	c.Builder.EnableCache = true
	c.Builder.ArtifactsDir = filepath.Join(root, "artifacts")
	c.Logging.Dir = filepath.Join(root, "logs")
	c.Deployer.SSHKeyPath = keyPath
	c.Deployer.StrictHostKey = false
	p := storage.Project{Name: "e2e", RepoURL: "http://deploy-target:8080/cgi-bin/git/.git", TargetBranch: "main", BuildCommand: "make clean && make all", ArtifactGlob: "myapp", DeployHost: host, DeployPort: int(port.Num()), DeployUser: "root", DeployPath: "/deploy", ServiceName: "myapp", Rootless: true}
	p.WebhookSecret, _ = storage.Encrypt(c.SecretKey, "e2e-secret")
	if e = db.Create(&p).Error; e != nil {
		t.Fatal(e)
	}
	runner, e := builder.New(db, c)
	if e != nil {
		t.Fatal(e)
	}
	defer runner.Client.Close()
	q := queue.New(db, runner, 1, 10*time.Minute, "replace")
	a := api.New(db, c, q, runner.Ping)
	q.Start()
	defer q.Shutdown(ctx)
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
}
