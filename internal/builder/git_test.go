package builder

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gitea-builder/internal/config"
	"gitea-builder/internal/deployer"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func TestGitCredentialHelperRestrictsDestination(t *testing.T) {
	directory := t.TempDir()
	for name, value := range map[string]string{"protocol": "https", "host": "example.org:443", "path": "team/private.git", "username": "fixture-user", "token": "fixture-test-token"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	helper := filepath.Join(directory, "helper")
	script := strings.ReplaceAll(gitCredentialHelper, "/tmp/gb-git", deployer.Quote(directory))
	if err := os.WriteFile(helper, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct{ name, operation, input, expected string }{
		{"matching", "get", "protocol=https\nhost=example.org:443\npath=team/private.git\n\n", "username=fixture-user\npassword=fixture-test-token\n"},
		{"different host", "get", "protocol=https\nhost=attacker.example.org\npath=team/private.git\n\n", ""},
		{"different repository", "get", "protocol=https\nhost=example.org:443\npath=team/other.git\n\n", ""},
		{"different protocol", "get", "protocol=http\nhost=example.org:443\npath=team/private.git\n\n", ""},
		{"missing path", "get", "protocol=https\nhost=example.org:443\n\n", ""},
		{"store ignored", "store", "protocol=https\nhost=example.org:443\npath=team/private.git\n\n", ""},
		{"erase ignored", "erase", "protocol=https\nhost=example.org:443\npath=team/private.git\n\n", ""},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			// Интерпретатор читает helper даже на noexec tmpfs; файл не обязан быть исполняемым.
			command := exec.Command("/bin/sh", helper, scenario.operation)
			command.Stdin = strings.NewReader(scenario.input)
			output, err := command.CombinedOutput()
			if err != nil || string(output) != scenario.expected {
				t.Fatal("credential scope check failed", err)
			}
		})
	}
}

func TestCheckoutDoesNotExposeCredentialErrors(t *testing.T) {
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	build := storage.Build{ProjectID: project.ID, Status: "running", Priority: "normal"}
	if err := db.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	step := storage.Step{BuildID: build.ID, Name: "clone", Status: "running"}
	if err := db.Create(&step).Error; err != nil {
		t.Fatal(err)
	}
	stepLog, err := NewLog(db, t.TempDir(), step)
	if err != nil {
		t.Fatal(err)
	}
	defer stepLog.Close()
	cfg := new(config.Config)
	cfg.SecretKey = bytes.Repeat([]byte{1}, 32)
	const token = "fixture-error-test-token"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.HasSuffix(request.URL.Path, "/_ping") {
			writer.Header().Set("API-Version", "1.47")
			fmt.Fprint(writer, "OK")
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(500)
		fmt.Fprintf(writer, `{"message":"%s"}`, token)
	}))
	defer server.Close()
	cfg.Builder.DockerHost = strings.Replace(server.URL, "http://", "tcp://", 1)
	docker, err := New(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer docker.Client.Close()
	project.GitCredentials, err = storage.SealGitCredentials(cfg.SecretKey, project.RepoURL, "fixture-user", token)
	if err != nil {
		t.Fatal(err)
	}
	if err := docker.checkout(context.Background(), "container", "git fetch", project, stepLog); err == nil || strings.Contains(err.Error(), token) {
		t.Fatal("Docker error disclosed credential")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := docker.checkout(ctx, "container", "git fetch", project, stepLog); !errors.Is(err, context.Canceled) {
		t.Fatal("checkout lost cancellation", err)
	}
	if err := docker.installGitCredentials(ctx, "container", project); !errors.Is(err, context.Canceled) {
		t.Fatal("credential installation lost cancellation", err)
	}
	project.GitCredentials = "invalid-ciphertext"
	if err := docker.checkout(context.Background(), "container", "git fetch", project, stepLog); err == nil || strings.Contains(err.Error(), token) {
		t.Fatal("invalid credentials accepted or disclosed")
	}
	if err := docker.installGitCredentials(context.Background(), "container", project); err == nil || strings.Contains(err.Error(), token) {
		t.Fatal("invalid build credentials accepted or disclosed")
	}
}

func TestExecCancellationWaitsForContainerRemoval(t *testing.T) {
	attached := make(chan struct{})
	removing := make(chan struct{})
	allowRemoval := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(allowRemoval) }) }
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case strings.HasSuffix(request.URL.Path, "/_ping"):
			writer.Header().Set("API-Version", "1.47")
			fmt.Fprint(writer, "OK")
		case strings.HasSuffix(request.URL.Path, "/exec"):
			fmt.Fprint(writer, `{"Id":"exec"}`)
		case strings.HasSuffix(request.URL.Path, "/start"):
			connection, buffered, err := writer.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer connection.Close()
			fmt.Fprint(buffered, "HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
			header := make([]byte, 8)
			header[0] = 1
			binary.BigEndian.PutUint32(header[4:], 1)
			buffered.Write(header)
			buffered.WriteByte('x')
			buffered.Flush()
			io.Copy(io.Discard, connection)
		case request.Method == "DELETE":
			close(removing)
			<-allowRemoval
			writer.WriteHeader(204)
		default:
			t.Errorf("unexpected Docker request %s", request.URL.Path)
			writer.WriteHeader(500)
		}
	}))
	defer func() { release(); server.Close() }()
	cfg := new(config.Config)
	cfg.Builder.DockerHost = strings.Replace(server.URL, "http://", "tcp://", 1)
	docker, err := New(testutil.DB(t), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer docker.Client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- docker.execOutput(ctx, "container", "sleep 600", nil, &gitReadyWriter{ready: attached}, io.Discard)
	}()
	select {
	case <-attached:
	case <-ctx.Done():
		t.Fatal("exec did not attach")
	}
	cancel()
	select {
	case <-removing:
	case <-time.After(5 * time.Second):
		t.Fatal("container removal did not start")
	}
	select {
	case <-result:
		t.Fatal("exec finished before container cleanup")
	default:
	}
	release()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("cancelled exec succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("exec did not finish after cleanup")
	}
}

// gitReadyWriter отмечает получение вывода после регистрации обработчика отмены.
type gitReadyWriter struct {
	once  sync.Once
	ready chan struct{}
}

func (writer *gitReadyWriter) Write(content []byte) (int, error) {
	writer.once.Do(func() { close(writer.ready) })
	return len(content), nil
}

func TestGitCAArchive(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	for _, scenario := range []struct {
		name    string
		content []byte
		valid   bool
	}{
		{"certificate", certificate, true},
		{"bundle", bytes.Repeat(certificate, 2), true},
		{"empty", nil, false},
		{"invalid certificate", []byte("-----BEGIN CERTIFICATE-----\nbm90LWE tY2VydA==\n-----END CERTIFICATE-----"), false},
		{"private key", append(bytes.Clone(certificate), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("secret")})...), false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			filename := filepath.Join(t.TempDir(), "ca.pem")
			if err := os.WriteFile(filename, scenario.content, 0o600); err != nil {
				t.Fatal(err)
			}
			archive, err := gitCAArchive(filename)
			if !scenario.valid {
				if err == nil {
					t.Fatal("invalid CA accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			reader := tar.NewReader(bytes.NewReader(archive))
			header, err := reader.Next()
			if err != nil {
				t.Fatal(err)
			}
			content, err := io.ReadAll(reader)
			if err != nil || header.Name != "gb-git-ca.pem" || header.Mode != 0o600 || !bytes.Equal(content, append(bytes.Clone(scenario.content), '\n')) {
				t.Fatal("CA archive differs from supplied certificates", err)
			}
		})
	}
	if _, err := gitCAArchive(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing CA accepted")
	}
}

func TestGitCheckoutWithCustomCA(t *testing.T) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable")
	}
	directory := t.TempDir()
	repository := filepath.Join(directory, "repository.git")
	for _, arguments := range [][]string{{"init", "--bare", repository}, {"-C", repository, "config", "http.receivepack", "true"}} {
		if output, err := exec.Command("git", arguments...).CombinedOutput(); err != nil {
			t.Fatalf("prepare repository: %s: %v", output, err)
		}
	}
	backend := &cgi.Handler{
		Path: gitPath,
		Args: []string{"http-backend"},
		Env:  []string{"GIT_PROJECT_ROOT=" + directory, "GIT_HTTP_EXPORT_ALL=1"},
	}
	var requireAuth atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if requireAuth.Load() {
			username, token, _ := request.BasicAuth()
			if username != "push-user" || token != "push-test-token" {
				writer.Header().Set("WWW-Authenticate", `Basic realm="Git"`)
				writer.WriteHeader(http.StatusUnauthorized)
				return
			}
		}
		backend.ServeHTTP(writer, request)
	}))
	defer server.Close()
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(filepath.Join(directory, "gb-git-ca.pem"), certificate, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_SSL_NO_VERIFY", "false")
	// Git отключает проверку при любом непустом GIT_SSL_NO_VERIFY, включая строку false.
	if err := os.Unsetenv("GIT_SSL_NO_VERIFY"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_SSL_CAINFO", "/etc/ssl/certs/ca-certificates.crt")
	command := "git ls-remote " + deployer.Quote(server.URL+"/repository.git")
	if err := exec.Command("/bin/sh", "-ec", command).Run(); err == nil {
		t.Fatal("untrusted server accepted")
	}
	prefix := strings.ReplaceAll(gitCABundleCommand+"; "+gitTLSCommand, "/tmp/", directory+"/")
	if output, err := exec.Command("/bin/sh", "-ec", prefix+command).CombinedOutput(); err != nil {
		t.Fatalf("custom CA checkout failed: %s: %v", output, err)
	}
	// Push запускается отдельным процессом с окружением рабочего контейнера.
	// Сертификаты сервера не устанавливаются в системное хранилище клиента.
	source := t.TempDir()
	for _, arguments := range [][]string{
		{"init", source},
		{"-C", source, "-c", "user.name=Builder", "-c", "user.email=builder@example.org", "commit", "--allow-empty", "-m", "release"},
		{"-C", source, "tag", "v1"},
	} {
		if output, err := exec.Command("git", arguments...).CombinedOutput(); err != nil {
			t.Fatalf("prepare release: %s: %v", output, err)
		}
	}
	pushArgs := []string{"-C", source, "push", server.URL + "/repository.git", "--tags"}
	if err := exec.Command("git", pushArgs...).Run(); err == nil {
		t.Fatal("push accepted an untrusted server")
	}
	push := exec.Command("git", pushArgs...)
	push.Env = append(os.Environ(), strings.ReplaceAll(gitCAEnvironment, "/tmp/", directory+"/"))
	if output, err := push.CombinedOutput(); err != nil {
		t.Fatalf("custom CA push failed: %s: %v", output, err)
	}
	requireAuth.Store(true)
	// Без helper даже доверенный сервер не получает авторизацию.
	unauthorized := exec.Command("git", pushArgs...)
	unauthorized.Env = append(push.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/bin/false")
	if err := unauthorized.Run(); err == nil {
		t.Fatal("push without credentials accepted")
	}
	credentials := storage.GitCredentials{RepositoryURL: server.URL + "/repository.git", Username: "push-user", Token: "push-test-token"}
	archive, err := gitCredentialArchive(credentials)
	if err != nil {
		t.Fatal(err)
	}
	extract := exec.Command("tar", "-x", "-f", "-", "-C", directory)
	extract.Stdin = bytes.NewReader(archive)
	if output, err := extract.CombinedOutput(); err != nil {
		t.Fatalf("install helper: %s: %v", output, err)
	}
	helper := strings.ReplaceAll(gitCredentialHelper, "/tmp/gb-git", deployer.Quote(filepath.Join(directory, "gb-git")))
	if err := os.WriteFile(filepath.Join(directory, "gb-git", "helper"), []byte(helper), 0o700); err != nil {
		t.Fatal(err)
	}
	environment := append(push.Environ(), "GIT_TERMINAL_PROMPT=0")
	for _, variable := range gitEnvironment(source, true) {
		environment = append(environment, strings.ReplaceAll(variable, "/tmp/gb-git", filepath.Join(directory, "gb-git")))
	}
	if output, err := exec.Command("git", "-C", source, "tag", "v2").CombinedOutput(); err != nil {
		t.Fatalf("new release tag: %s: %v", output, err)
	}
	authorized := exec.Command("git", pushArgs...)
	authorized.Env = environment
	if output, err := authorized.CombinedOutput(); err != nil {
		t.Fatalf("authorized push with CA failed: %s: %v", output, err)
	}
	mismatch := exec.Command("git", "-C", source, "push", server.URL+"/other.git", "--tags")
	mismatch.Env = environment
	if err := mismatch.Run(); err == nil {
		t.Fatal("helper authorized a different repository")
	}
	if output, err := exec.Command("git", "-C", repository, "rev-parse", "refs/tags/v2").CombinedOutput(); err != nil {
		t.Fatalf("authenticated release tag was not pushed: %s: %v", output, err)
	}
	if output, err := exec.Command("git", "-C", repository, "rev-parse", "refs/tags/v1").CombinedOutput(); err != nil {
		t.Fatalf("release tag was not pushed: %s: %v", output, err)
	}
	wrongHost := strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
	if err := exec.Command("/bin/sh", "-ec", prefix+"git ls-remote "+deployer.Quote(wrongHost+"/repository.git")).Run(); err == nil {
		t.Fatal("certificate hostname mismatch accepted")
	}
}

// TestGitCheckoutTags проверяет доступность всех тегов и сохранение коммита при сборке ветки и SHA.
func TestGitCheckoutTags(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(t *testing.T, dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	for _, fixture := range []struct {
		name string
		tags bool
	}{
		{"with tags", true},
		{"without tags", false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			repository := t.TempDir()
			git(t, repository, "init", "-b", "main")
			git(t, repository, "config", "user.name", "Builder")
			git(t, repository, "config", "user.email", "builder@example.org")
			git(t, repository, "commit", "--allow-empty", "-m", "first")
			git(t, repository, "commit", "--allow-empty", "-m", "previous")
			previous := git(t, repository, "rev-parse", "HEAD")
			git(t, repository, "commit", "--allow-empty", "-m", "release")
			release := git(t, repository, "rev-parse", "HEAD")
			git(t, repository, "branch", "release", release)
			git(t, repository, "commit", "--allow-empty", "-m", "untagged")
			git(t, repository, "checkout", "-b", "other", previous)
			git(t, repository, "commit", "--allow-empty", "-m", "other release")
			if fixture.tags {
				for _, tag := range []struct{ name, ref string }{
					{"1.0.0", previous},
					{"1.2.0", release},
					{"1.10.0", "other"},
				} {
					git(t, repository, "tag", tag.name+".0", tag.ref)
					git(t, repository, "tag", "-a", tag.name+".1", tag.ref, "-m", tag.name)
				}
			}
			for _, ref := range []string{release, "release", "main"} {
				t.Run(ref, func(t *testing.T) {
					dir := t.TempDir()
					cmd := exec.Command("/bin/sh", "-ec", gitCheckoutCommand("file://"+repository, ref))
					cmd.Dir = dir
					if output, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("checkout: %v\n%s", err, output)
					}
					if tags, want := git(t, dir, "tag", "--list"), git(t, repository, "tag", "--list"); tags != want {
						t.Fatalf("tags = %q, want %q", tags, want)
					}
					for _, revision := range []string{"HEAD", "FETCH_HEAD"} {
						if got, want := git(t, dir, "rev-parse", revision), git(t, repository, "rev-parse", ref); got != want {
							t.Fatalf("%s = %s, want %s", revision, got, want)
						}
					}
					if branch := git(t, dir, "branch", "--show-current"); branch != "" {
						t.Fatalf("HEAD is not detached: %s", branch)
					}
					if count := git(t, dir, "rev-list", "--count", "HEAD"); count != "1" {
						t.Fatalf("history depth = %s", count)
					}
					if fixture.tags {
						for _, tag := range strings.Fields(git(t, repository, "tag", "--list")) {
							if git(t, dir, "rev-parse", "refs/tags/"+tag) != git(t, repository, "rev-parse", "refs/tags/"+tag) {
								t.Fatalf("tag object changed: %s", tag)
							}
							if count := git(t, dir, "rev-list", "--count", tag); count != "1" {
								t.Fatalf("tag %s history depth = %s", tag, count)
							}
						}
					}
					// Повторяем выбор версии приложением, включая сборку коммита без тега.
					version := exec.Command("/bin/sh", "-ec", "git tag -l | sort -V | tail -n1")
					version.Dir = dir
					output, err := version.CombinedOutput()
					if err != nil {
						t.Fatalf("version: %v\n%s", err, output)
					}
					wantVersion := ""
					if fixture.tags {
						wantVersion = "1.10.0.1"
					}
					if got := strings.TrimSpace(string(output)); got != wantVersion {
						t.Fatalf("version = %q, want %q", got, wantVersion)
					}
				})
			}
		})
	}
}
