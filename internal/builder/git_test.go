package builder

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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
	project.GitCredentials = "invalid-ciphertext"
	if err := docker.checkout(context.Background(), "container", "git fetch", project, stepLog); err == nil || strings.Contains(err.Error(), token) {
		t.Fatal("invalid credentials accepted or disclosed")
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
