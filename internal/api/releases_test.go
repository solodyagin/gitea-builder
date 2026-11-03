package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitea-builder/internal/storage"
)

func TestReleasePermissionsRollbackAndIntegrity(t *testing.T) {
	api, handler, project, admin := fixture(t)
	api.Config.Builder.ArtifactsDir = t.TempDir()
	build := storage.Build{ProjectID: project.ID, CommitSHA: strings.Repeat("a", 40), Ref: "main", Status: "success", Priority: "normal"}
	if err := api.DB.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(api.Config.Builder.ArtifactsDir, fmt.Sprint(build.ID))
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "app"), []byte("binary"), 0o755)
	artifacts, err := storage.ArtifactManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	release := storage.Release{ProjectID: project.ID, BuildID: build.ID, ArtifactBuildID: build.ID, Status: "success", CommitSHA: build.CommitSHA, Artifacts: artifacts, Targets: []storage.ReleaseTarget{{Host: "app.internal", Status: "success"}}}
	if err := api.DB.Create(&release).Error; err != nil {
		t.Fatal(err)
	}
	listURL := fmt.Sprintf("/api/projects/%d/releases", project.ID)
	rollbackURL := fmt.Sprintf("/api/releases/%d/rollback", release.ID)
	_, viewer := permissionUser(t, api, storage.User{Username: "reader", Role: "viewer"})
	_, operator := permissionUser(t, api, storage.User{Username: "runner", Role: "developer"})
	if response := req(handler, "GET", listURL, viewer, ""); response.Code != 200 || !strings.Contains(response.Body.String(), artifacts[0].SHA256) {
		t.Fatal(response.Code, response.Body.String())
	}
	if response := req(handler, "POST", rollbackURL, viewer, ""); response.Code != 403 {
		t.Fatal(response.Code)
	}
	response := req(handler, "POST", rollbackURL, operator, "")
	if response.Code != 202 {
		t.Fatal(response.Code, response.Body.String())
	}
	var result struct {
		BuildID uint `json:"build_id"`
	}
	json.Unmarshal(response.Body.Bytes(), &result)
	var queued storage.Build
	api.DB.First(&queued, result.BuildID)
	if queued.SourceReleaseID == nil || *queued.SourceReleaseID != release.ID || queued.TriggeredBy != "rollback" {
		t.Fatal(queued)
	}
	if response := req(handler, "POST", rollbackURL, admin, ""); response.Code != 202 || !strings.Contains(response.Body.String(), `"duplicate":true`) {
		t.Fatal(response.Code, response.Body.String())
	}
	os.WriteFile(filepath.Join(dir, "app"), []byte("tampered"), 0o755)
	if response := req(handler, "POST", rollbackURL, admin, ""); response.Code != 409 {
		t.Fatal("corrupt release queued", response.Code)
	}
	owner, _ := permissionUser(t, api, storage.User{Username: "other", Role: "viewer"})
	project.OwnerID = &owner.ID
	api.DB.Save(&project)
	if response := req(handler, "GET", listURL, viewer, ""); response.Code != 404 {
		t.Fatal("private releases exposed", response.Code)
	}
	if response := req(handler, "POST", rollbackURL, operator, ""); response.Code != 404 {
		t.Fatal("private rollback allowed", response.Code)
	}
}

func TestProjectHealthSettingsValidation(t *testing.T) {
	_, handler, project, admin := fixture(t)
	url := fmt.Sprintf("/api/projects/%d", project.ID)
	valid := `{"auto_rollback":true,"health_check":{"url":"http://app.internal/health","expected_status":200,"timeout_seconds":30,"successes":2}}`
	if response := req(handler, "PATCH", url, admin, valid); response.Code != 200 || !strings.Contains(response.Body.String(), `"auto_rollback":true`) {
		t.Fatal(response.Code, response.Body.String())
	}
	for _, body := range []string{
		`{"health_check":{"url":"file:///etc/passwd","expected_status":200,"timeout_seconds":30,"successes":2}}`,
		`{"health_check":{"url":"http://user:secret@host/health","expected_status":200,"timeout_seconds":30,"successes":2}}`,
		`{"health_check":{"url":"http://host/health","expected_status":200,"timeout_seconds":301,"successes":2}}`,
	} {
		if response := req(handler, "PATCH", url, admin, body); response.Code != 400 {
			t.Fatal(body, response.Code)
		}
	}
	if response := req(handler, "PATCH", url, admin, `{"health_check":null,"auto_rollback":false}`); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
}
