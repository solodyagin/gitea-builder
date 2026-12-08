package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"gitea-builder/internal/storage"
)

func artifactFixture(t *testing.T) (*API, http.Handler, storage.Build, string, string) {
	t.Helper()
	api, handler, project, token := fixture(t)
	api.Config.Builder.ArtifactsDir = t.TempDir()
	build := storage.Build{ProjectID: project.ID, Ref: "main", Status: "success", Priority: "normal"}
	if err := api.DB.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	step := storage.Step{BuildID: build.ID, Name: "collect", Status: "success"}
	if err := api.DB.Create(&step).Error; err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(api.Config.Builder.ArtifactsDir, fmt.Sprint(build.ID))
	if err := os.MkdirAll(filepath.Join(directory, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"app": "binary\x00data", "nested/данные.txt": "hello", "empty": ""} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(value), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return api, handler, build, token, directory
}

func TestArtifactDownloads(t *testing.T) {
	_, handler, build, token, _ := artifactFixture(t)
	base := fmt.Sprintf("/api/builds/%d/artifacts", build.ID)
	response := req(handler, "GET", base, token, "")
	var listing struct {
		Items []storage.Artifact `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &listing); err != nil || response.Code != 200 || len(listing.Items) != 3 {
		t.Fatal(response.Code, response.Body.String(), err)
	}
	expectedHashes := map[string]string{"app": "binary\x00data", "nested/данные.txt": "hello", "empty": ""}
	for _, item := range listing.Items {
		contents, exists := expectedHashes[item.Path]
		if !exists || item.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(contents))) {
			t.Fatalf("unexpected artifact checksum: %+v", item)
		}
	}
	for name, expected := range map[string]string{"app": "binary\x00data", "nested/данные.txt": "hello", "empty": ""} {
		response = req(handler, "GET", base+"/download?path="+url.QueryEscape(name), token, "")
		if response.Code != 200 || response.Body.String() != expected {
			t.Fatal(name, response.Code, response.Body.String())
		}
		for header, value := range map[string]string{"Cache-Control": "no-store", "X-Content-Type-Options": "nosniff", "Content-Type": "application/octet-stream"} {
			if response.Header().Get(header) != value {
				t.Fatal(header, response.Header())
			}
		}
		if !strings.HasPrefix(response.Header().Get("Content-Disposition"), "attachment;") {
			t.Fatal(response.Header())
		}
	}
	response = req(handler, "GET", base+"/archive", token, "")
	archive, err := zip.NewReader(bytes.NewReader(response.Body.Bytes()), int64(response.Body.Len()))
	if err != nil || response.Code != 200 {
		t.Fatal(response.Code, err)
	}
	if len(archive.File) != 3 {
		t.Fatal(archive.File)
	}
	expected := map[string]string{"app": "binary\x00data", "nested/данные.txt": "hello", "empty": ""}
	for _, file := range archive.File {
		reader, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		reader.Close()
		value, exists := expected[file.Name]
		if err != nil || !exists || string(data) != value || file.Mode().Perm() != 0o700 {
			t.Fatal(file.Name, string(data), file.Mode(), err)
		}
	}
}

func TestArtifactPermissionsAndStates(t *testing.T) {
	api, handler, build, admin, directory := artifactFixture(t)
	base := fmt.Sprintf("/api/builds/%d/artifacts", build.ID)
	owner, ownerToken := permissionUser(t, api, storage.User{Username: "owner", Role: "viewer"})
	_, otherToken := permissionUser(t, api, storage.User{Username: "other", Role: "viewer"})
	for _, suffix := range []string{"", "/download?path=app", "/archive"} {
		if response := req(handler, "GET", base+suffix, "", ""); response.Code != 401 {
			t.Fatal(response.Code)
		}
		if response := req(handler, "GET", base+suffix, otherToken, ""); response.Code != 200 {
			t.Fatal(response.Code, response.Body.String())
		}
	}
	if err := api.DB.Model(&storage.Project{}).Where("id = ?", build.ProjectID).Update("owner_id", owner.ID).Error; err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "/download?path=app", "/archive"} {
		for _, token := range []string{admin, ownerToken} {
			if response := req(handler, "GET", base+suffix, token, ""); response.Code != 200 {
				t.Fatal(response.Code)
			}
		}
		if response := req(handler, "GET", base+suffix, otherToken, ""); response.Code != 404 {
			t.Fatal(response.Code)
		}
	}
	for _, status := range []string{"failed", "cancelled", "success", "running", "pending", "cancel_requested"} {
		api.DB.Model(&build).Update("status", status)
		expected := 409
		if storage.Terminal(status) {
			expected = 200
		}
		for _, suffix := range []string{"", "/archive", "/download?path=app"} {
			if response := req(handler, "GET", base+suffix, admin, ""); response.Code != expected {
				t.Fatal(status, response.Code, response.Body.String())
			}
		}
	}
	api.DB.Model(&build).Update("status", "success")
	api.DB.Model(&storage.Step{}).Where("build_id = ?", build.ID).Update("status", "failed")
	if response := req(handler, "GET", base, admin, ""); response.Code != 404 {
		t.Fatal(response.Code)
	}
	api.DB.Model(&storage.Step{}).Where("build_id = ?", build.ID).Update("status", "success")
	api.DB.Model(&build).Update("artifacts_expired_at", time.Now())
	for _, suffix := range []string{"", "/archive", "/download?path=app"} {
		if response := req(handler, "GET", base+suffix, admin, ""); response.Code != 410 {
			t.Fatal(response.Code)
		}
	}
	api.DB.Model(&build).Update("artifacts_expired_at", nil)
	os.RemoveAll(directory)
	if response := req(handler, "GET", base, admin, ""); response.Code != 404 {
		t.Fatal(response.Code)
	}
}

func TestArtifactSources(t *testing.T) {
	api, handler, source, token, _ := artifactFixture(t)
	release := storage.Release{ProjectID: source.ProjectID, BuildID: source.ID, ArtifactBuildID: source.ID, Status: "success", Artifacts: []storage.Artifact{}, Targets: []storage.ReleaseTarget{}}
	if err := api.DB.Create(&release).Error; err != nil {
		t.Fatal(err)
	}
	otherProject := storage.Project{Name: "other-source", RepoURL: "https://example.org/other.git", TargetBranch: "main"}
	if err := api.DB.Create(&otherProject).Error; err != nil {
		t.Fatal(err)
	}
	for _, promotion := range []bool{false, true} {
		build := storage.Build{ProjectID: source.ProjectID, SourceReleaseID: &release.ID, Promotion: promotion, Status: "failed", Priority: "normal"}
		if err := api.DB.Create(&build).Error; err != nil {
			t.Fatal(err)
		}
		base := fmt.Sprintf("/api/builds/%d/artifacts", build.ID)
		if response := req(handler, "GET", base+"/download?path=app", token, ""); response.Code != 200 || response.Body.String() != "binary\x00data" {
			t.Fatal(response.Code, response.Body.String())
		}
		response := req(handler, "GET", base, token, "")
		expected := fmt.Sprintf("%x", sha256.Sum256([]byte("binary\x00data")))
		if response.Code != 200 || !strings.Contains(response.Body.String(), expected) {
			t.Fatal(response.Code, response.Body.String())
		}
		api.DB.Model(&source).Update("artifacts_expired_at", time.Now())
		if response := req(handler, "GET", base, token, ""); response.Code != 410 {
			t.Fatal(response.Code)
		}
		api.DB.Model(&source).Update("artifacts_expired_at", nil)
		api.DB.Model(&release).Update("artifacts_expired_at", time.Now())
		if response := req(handler, "GET", base, token, ""); response.Code != 410 {
			t.Fatal(response.Code)
		}
		api.DB.Model(&release).Update("artifacts_expired_at", nil)
		if err := api.DB.Model(&release).Update("project_id", otherProject.ID).Error; err != nil {
			t.Fatal(err)
		}
		if response := req(handler, "GET", base, token, ""); response.Code != 404 {
			t.Fatal(response.Code)
		}
		api.DB.Model(&release).Update("project_id", source.ProjectID)
	}
	// Для S3 используется тот же локальный комплект, без обращения к удалённому серверу.
	server := storage.DeployServer{Name: "S3", Kind: "s3", Port: 22, S3Bucket: "test-bucket"}
	if err := api.DB.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	if err := api.DB.Model(&storage.Project{}).Where("id = ?", source.ProjectID).Update("deploy_server_id", server.ID).Error; err != nil {
		t.Fatal(err)
	}
	if response := req(handler, "GET", fmt.Sprintf("/api/builds/%d/artifacts/archive", source.ID), token, ""); response.Code != 200 {
		t.Fatal(response.Code)
	}
}

func TestArtifactUnsafePaths(t *testing.T) {
	_, handler, build, token, directory := artifactFixture(t)
	base := fmt.Sprintf("/api/builds/%d/artifacts", build.ID)
	for _, name := range []string{"", ".", "..", "../app", "/app", "nested/../app", `nested\app`, "app\nheader", "app\x00"} {
		if response := req(handler, "GET", base+"/download?path="+url.QueryEscape(name), token, ""); response.Code != 400 {
			t.Fatal(name, response.Code)
		}
	}
	if response := req(handler, "GET", base+"/download?path=missing", token, ""); response.Code != 404 {
		t.Fatal(response.Code)
	}
	outside := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(outside, []byte("secret"), 0o600)
	for _, target := range []string{outside, filepath.Join(directory, "app"), filepath.Dir(outside)} {
		link := filepath.Join(directory, "link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		for _, suffix := range []string{"", "/archive", "/download?path=app", "/download?path=link"} {
			if response := req(handler, "GET", base+suffix, token, ""); response.Code != 409 || strings.Contains(response.Body.String(), outside) {
				t.Fatal(response.Code, response.Body.String())
			}
		}
		os.Remove(link)
	}
	if err := syscall.Mkfifo(filepath.Join(directory, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if response := req(handler, "GET", base+"/archive", token, ""); response.Code != 409 {
		t.Fatal(response.Code)
	}
}

func TestArtifactSnapshotAndCancellation(t *testing.T) {
	_, _, _, _, directory := artifactFixture(t)
	temporaryDirectory := t.TempDir()
	t.Setenv("TMPDIR", temporaryDirectory)
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	items, err := listBuildArtifacts(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	for _, archive := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if file, err := prepareArtifactDownload(ctx, root, items, "app", archive); err == nil || file != nil {
			t.Fatal("cancelled snapshot succeeded")
		}
		files, err := os.ReadDir(temporaryDirectory)
		if err != nil || len(files) != 0 {
			t.Fatal("temporary file leaked", files, err)
		}
	}
	snapshot, err := prepareArtifactDownload(context.Background(), root, items, "app", false)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(snapshot.Name())
	defer snapshot.Close()
	if err := os.RemoveAll(directory); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(snapshot)
	if err != nil || string(data) != "binary\x00data" {
		t.Fatal("snapshot lost after cleanup", err)
	}
}

func TestArtifactCancelledRequest(t *testing.T) {
	_, handler, build, token, _ := artifactFixture(t)
	temporaryDirectory := t.TempDir()
	t.Setenv("TMPDIR", temporaryDirectory)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request := httptest.NewRequest("GET", fmt.Sprintf("/api/builds/%d/artifacts/archive", build.ID), nil).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 408 {
		t.Fatal(response.Code, response.Body.String())
	}
	files, err := os.ReadDir(temporaryDirectory)
	if err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

type pausedArtifactResponse struct {
	*httptest.ResponseRecorder
	started chan struct{}
	resume  chan struct{}
	paused  bool
}

func (response *pausedArtifactResponse) Write(data []byte) (int, error) {
	if !response.paused {
		response.paused = true
		close(response.started)
		<-response.resume
	}
	return response.ResponseRecorder.Write(data)
}

func TestArtifactDownloadDoesNotBlockCleanup(t *testing.T) {
	api, handler, build, token, directory := artifactFixture(t)
	api.Config.Logging.Dir = t.TempDir()
	api.Config.Retention.ArtifactDays = 1
	api.Config.Retention.KeepArtifacts = 0
	if err := api.DB.Model(&build).Updates(map[string]any{"status": "failed", "finished_at": time.Now().Add(-48 * time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	temporaryDirectory := t.TempDir()
	t.Setenv("TMPDIR", temporaryDirectory)
	response := &pausedArtifactResponse{ResponseRecorder: httptest.NewRecorder(), started: make(chan struct{}), resume: make(chan struct{})}
	request := httptest.NewRequest("GET", fmt.Sprintf("/api/builds/%d/artifacts/archive", build.ID), nil)
	request.Header.Set("Authorization", "Bearer "+token)
	done := make(chan struct{})
	go func() { defer close(done); handler.ServeHTTP(response, request) }()
	defer func() {
		close(response.resume)
		<-done
		archive, err := zip.NewReader(bytes.NewReader(response.Body.Bytes()), int64(response.Body.Len()))
		if err != nil || response.Code != 200 || len(archive.File) != 3 {
			t.Error("download lost after cleanup", response.Code, err)
		}
		files, err := os.ReadDir(temporaryDirectory)
		if err != nil || len(files) != 0 {
			t.Error("snapshot leaked after response", files, err)
		}
	}()
	select {
	case <-response.started:
	case <-time.After(5 * time.Second):
		t.Fatal("download did not start")
	}
	cleanup := make(chan error, 1)
	go func() { _, err := api.Storage.Cleanup(context.Background(), false); cleanup <- err }()
	select {
	case err := <-cleanup:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("network transfer blocked cleanup")
	}
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Fatal("original artifacts not removed", err)
	}
	if result := req(handler, "GET", fmt.Sprintf("/api/builds/%d/artifacts", build.ID), token, ""); result.Code != 410 {
		t.Fatal(result.Code)
	}
	// Отдельный снимок всё ещё существует, пока клиент не закончит чтение.
	files, err := os.ReadDir(temporaryDirectory)
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
}

func TestArtifactLimitsAndRootLinks(t *testing.T) {
	_, handler, build, token, directory := artifactFixture(t)
	base := fmt.Sprintf("/api/builds/%d/artifacts", build.ID)
	file, err := os.Create(filepath.Join(directory, "large"))
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(512*1024*1024 + 1); err != nil {
		t.Fatal(err)
	}
	file.Close()
	if result := req(handler, "GET", base, token, ""); result.Code != 409 {
		t.Fatal(result.Code)
	}
	os.Remove(filepath.Join(directory, "large"))
	moved := directory + "-saved"
	if err := os.Rename(directory, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, directory); err != nil {
		t.Fatal(err)
	}
	if result := req(handler, "GET", base+"/archive", token, ""); result.Code != 409 {
		t.Fatal(result.Code)
	}
}

func TestArtifactListUsesPersistedBaseline(t *testing.T) {
	api, handler, build, token, dir := artifactFixture(t)
	base := fmt.Sprintf("/api/builds/%d/artifacts", build.ID)
	first := req(handler, "GET", base, token, "")
	if first.Code != 200 {
		t.Fatal(first.Code, first.Body.String())
	}
	var manifest storage.BuildArtifactManifest
	if err := api.DB.First(&manifest, "build_id = ?", build.ID).Error; err != nil || len(manifest.Artifacts) != 3 {
		t.Fatal(manifest, err)
	}
	// Повторный запрос возвращает исходные суммы даже после замены содержимого файла того же размера.
	if err := os.WriteFile(filepath.Join(dir, "app"), []byte("changed!!!!"), 0o700); err != nil {
		t.Fatal(err)
	}
	repeated := req(handler, "GET", base, token, "")
	if repeated.Code != 200 || repeated.Body.String() != first.Body.String() {
		t.Fatal(repeated.Code, repeated.Body.String())
	}
	if err := storage.VerifyArtifacts(dir, manifest.Artifacts); err == nil {
		t.Fatal("integrity check reused cached checksums")
	}
	api.DB.Model(&build).Update("artifacts_expired_at", time.Now())
	if response := req(handler, "GET", base, token, ""); response.Code != 410 {
		t.Fatal("cached manifest bypassed expiration", response.Code)
	}
}
