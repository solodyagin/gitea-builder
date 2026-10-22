package deployer

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

func TestS3Upload(t *testing.T) {
	c := &Client{Config: &config.Config{SecretKey: bytes.Repeat([]byte{1}, 32)}}
	encrypt := func(s string) string {
		v, err := storage.Encrypt(c.Config.SecretKey, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	target := &storage.DeployServer{Kind: "s3", S3Bucket: "test-bucket", S3Region: "us-east-1", S3PathStyle: true, S3AccessKey: encrypt("test-access"), S3SecretKey: encrypt("test-secret"), S3SessionToken: encrypt("test-token")}
	p := storage.Project{S3Target: target, DeployPath: "release/v1/"}
	var received int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received++
		body, _ := io.ReadAll(r.Body)
		if r.Method != "PUT" || r.URL.Path != "/test-bucket/release/v1/site/index.html" || string(body) != "<html>hello</html>" {
			t.Errorf("incorrect object: %s %s %q", r.Method, r.URL.Path, body)
		}
		if !strings.Contains(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=test-access/") || r.Header.Get("X-Amz-Security-Token") != "test-token" {
			t.Error("missing signed credentials")
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
			t.Error("missing MIME type")
		}
		w.Header().Set("ETag", `"abc"`)
	}))
	defer srv.Close()
	target.S3Endpoint = srv.URL
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "site"), 0o700)
	os.WriteFile(filepath.Join(dir, "site", "index.html"), []byte("<html>hello</html>"), 0o600)
	var logs bytes.Buffer
	if err := c.UploadS3(context.Background(), p, dir, &logs); err != nil {
		t.Fatal(err)
	}
	if received != 1 || !strings.Contains(logs.String(), "release/v1/site/index.html") || strings.Contains(logs.String(), "test-secret") {
		t.Fatal("bad upload/log output")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.UploadS3(ctx, p, dir, io.Discard); err != context.Canceled {
		t.Fatal(err)
	}
	if received != 1 {
		t.Fatal("request after cancellation")
	}
	for _, prefix := range []string{"../escape", "/absolute", "a/../b", "a\\b"} {
		p.DeployPath = prefix
		if c.UploadS3(context.Background(), p, dir, io.Discard) == nil {
			t.Fatal("accepted unsafe prefix")
		}
	}
	p.DeployPath = ""
	if c.UploadS3(context.Background(), p, t.TempDir(), io.Discard) == nil {
		t.Fatal("accepted empty artifacts")
	}
	links := t.TempDir()
	os.Symlink(filepath.Join(dir, "site", "index.html"), filepath.Join(links, "link"))
	if c.UploadS3(context.Background(), p, links, io.Discard) == nil {
		t.Fatal("accepted symlink")
	}
	target.S3SecretKey = "invalid"
	if c.UploadS3(context.Background(), p, dir, io.Discard) == nil {
		t.Fatal("accepted invalid ciphertext")
	}
	target.S3SecretKey = ""
	if c.UploadS3(context.Background(), p, dir, io.Discard) == nil {
		t.Fatal("used ambient credentials")
	}
	p.S3Target = nil
	if c.UploadS3(context.Background(), p, dir, io.Discard) == nil {
		t.Fatal("accepted nil destination")
	}
}

func TestS3FailureDoesNotExposeCredentials(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		io.WriteString(w, `<Error><Code>AccessDenied</Code><Message>secret-value</Message></Error>`)
	}))
	defer srv.Close()
	c := &Client{Config: &config.Config{SecretKey: bytes.Repeat([]byte{2}, 32)}}
	key, _ := storage.Encrypt(c.Config.SecretKey, "secret-value")
	p := storage.Project{S3Target: &storage.DeployServer{S3Endpoint: srv.URL, S3PathStyle: true, S3Bucket: "test-bucket", S3Region: "us-east-1", S3AccessKey: key, S3SecretKey: key}}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "file"), []byte("data"), 0o600)
	err := c.UploadS3(context.Background(), p, dir, io.Discard)
	if err == nil || strings.Contains(err.Error(), "secret-value") {
		t.Fatal("unsafe error", err)
	}
}

func TestS3CancelsActiveUpload(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		close(started)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	c := &Client{Config: &config.Config{SecretKey: bytes.Repeat([]byte{3}, 32)}}
	key, _ := storage.Encrypt(c.Config.SecretKey, "test-key")
	p := storage.Project{S3Target: &storage.DeployServer{S3Endpoint: srv.URL, S3PathStyle: true, S3Bucket: "test-bucket", S3Region: "us-east-1", S3AccessKey: key, S3SecretKey: key}}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "data"), []byte("payload"), 0o600)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.UploadS3(ctx, p, dir, io.Discard) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("upload did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("upload did not stop")
	}
}
