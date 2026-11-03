package api

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

func TestStorageAdminAndReleasePinPermissions(t *testing.T) {
	api, handler, project, admin := fixture(t)
	api.Config.Builder.ArtifactsDir = filepath.Join(t.TempDir(), "artifacts")
	api.Config.Logging.Dir = filepath.Join(t.TempDir(), "logs")
	api.Config.Retention = config.Retention{Interval: time.Hour, KeepArtifacts: 1, ArtifactDays: 30, LogDays: 30}
	_, viewer := permissionUser(t, api, storage.User{Username: "retention-reader", Role: "viewer"})
	_, operator := permissionUser(t, api, storage.User{Username: "retention-runner", Role: "developer"})
	for _, token := range []string{viewer, operator} {
		if response := req(handler, "GET", "/api/storage", token, ""); response.Code != 403 {
			t.Fatal(response.Code)
		}
		if response := req(handler, "POST", "/api/storage/cleanup", token, `{"dry_run":false}`); response.Code != 403 {
			t.Fatal(response.Code)
		}
	}
	if response := req(handler, "GET", "/api/storage", admin, ""); response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	old := time.Now().Add(-90 * 24 * time.Hour)
	build := storage.Build{ProjectID: project.ID, CommitSHA: "old", Ref: "main", Status: "success", Priority: "normal", QueuedAt: old, FinishedAt: &old}
	api.DB.Create(&build)
	dir := filepath.Join(api.Config.Builder.ArtifactsDir, fmt.Sprint(build.ID))
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "app"), []byte("binary"), 0o600)
	manifest, err := storage.ArtifactManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	release := storage.Release{ProjectID: project.ID, BuildID: build.ID, ArtifactBuildID: build.ID, Status: "success", CommitSHA: "old", Artifacts: manifest, Targets: []storage.ReleaseTarget{}}
	if err := api.DB.Create(&release).Error; err != nil {
		t.Fatal(err)
	}
	url := fmt.Sprintf("/api/releases/%d", release.ID)
	if response := req(handler, "PATCH", url, operator, `{"pinned":true}`); response.Code != 403 {
		t.Fatal("operator changed retention protection", response.Code)
	}
	if response := req(handler, "PATCH", url, admin, `{"pinned":true}`); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	if response := req(handler, "PATCH", url, admin, `{}`); response.Code != 400 {
		t.Fatal("missing pinned bool accepted")
	}
	owner, ownerToken := permissionUser(t, api, storage.User{Username: "release-owner", Role: "viewer"})
	project.OwnerID = &owner.ID
	api.DB.Save(&project)
	if response := req(handler, "PATCH", url, ownerToken, `{"pinned":false}`); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	if response := req(handler, "PATCH", url, viewer, `{"pinned":true}`); response.Code != 404 {
		t.Fatal("private release exposed", response.Code)
	}
	if err := api.DB.Model(&release).Update("artifacts_expired_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	if response := req(handler, "PATCH", url, admin, `{"pinned":true}`); response.Code != 409 {
		t.Fatal("expired artifacts pinned", response.Code)
	}
	if response := req(handler, "POST", fmt.Sprintf("%s/rollback", url), admin, ""); response.Code != 409 {
		t.Fatal("expired artifacts queued", response.Code)
	}
}

func TestCleanupDefaultsToPreviewAndExpiredLogsReturnGone(t *testing.T) {
	api, handler, project, admin := fixture(t)
	api.Config.Builder.ArtifactsDir = filepath.Join(t.TempDir(), "artifacts")
	api.Config.Logging.Dir = filepath.Join(t.TempDir(), "logs")
	api.Config.Retention = config.Retention{Interval: time.Hour, KeepArtifacts: 1, LogDays: 1}
	old := time.Now().Add(-48 * time.Hour)
	build := storage.Build{ProjectID: project.ID, CommitSHA: "old", Ref: "main", Status: "success", Priority: "normal", QueuedAt: old, FinishedAt: &old}
	api.DB.Create(&build)
	dir := filepath.Join(api.Config.Logging.Dir, fmt.Sprint(build.ID))
	os.MkdirAll(dir, 0o700)
	filename := filepath.Join(dir, "1.log")
	os.WriteFile(filename, []byte("{}\n"), 0o600)
	step := storage.Step{BuildID: build.ID, Name: "build", Status: "success", LogFilePath: filename}
	api.DB.Create(&step)
	if response := req(handler, "POST", "/api/storage/cleanup", admin, `{}`); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	if _, err := os.Stat(filename); err != nil {
		t.Fatal("implicit destructive cleanup")
	}
	if response := req(handler, "POST", "/api/storage/cleanup", admin, `{"dry_run":false}`); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	for _, suffix := range []string{"", "?download=1", "/stream"} {
		url := fmt.Sprintf("/api/builds/%d/steps/%d/logs%s", build.ID, step.ID, suffix)
		if response := req(handler, "GET", url, admin, ""); response.Code != 410 {
			t.Fatal(url, response.Code, response.Body.String())
		}
	}
	if _, err := api.Storage.Cleanup(context.Background(), true); err != nil {
		t.Fatal(err)
	}
}
