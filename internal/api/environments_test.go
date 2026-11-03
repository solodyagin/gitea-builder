package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitea-builder/internal/storage"
)

func environmentTargets(t *testing.T, api *API, project *storage.Project) {
	t.Helper()
	server := storage.DeployServer{Name: "environment-server", Kind: "ssh", Host: "app.internal", Port: 22, User: "deploy", AllowPersonalProjects: true}
	key, err := storage.Encrypt(api.Config.SecretKey, "fixture-key-not-used-for-SSH")
	if err != nil {
		t.Fatal(err)
	}
	server.SSHKey = key
	if err := api.DB.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	project.Environments = &storage.Environments{
		Staging:    storage.EnvironmentConfig{DeployTargets: []storage.DeployTarget{{ServerID: server.ID, Artifact: "app", DeployPath: "/opt/staging/app", ServiceName: "app-staging"}}},
		Production: storage.EnvironmentConfig{DeployTargets: []storage.DeployTarget{{ServerID: server.ID, Artifact: "app", DeployPath: "/opt/production/app", ServiceName: "app-production"}}, AutoRollback: true},
	}
	if err := api.DB.Save(project).Error; err != nil {
		t.Fatal(err)
	}
}

func TestEnvironmentPromotionPermissionsHistoryAndIntegrity(t *testing.T) {
	api, handler, project, admin := fixture(t)
	environmentTargets(t, api, &project)
	api.Config.Builder.ArtifactsDir = t.TempDir()
	_, operator := permissionUser(t, api, storage.User{Username: "stage-operator", Role: "developer"})
	_, viewer := permissionUser(t, api, storage.User{Username: "stage-viewer", Role: "viewer"})
	for _, token := range []string{operator, admin} {
		response := req(handler, "POST", "/api/builds", token, fmt.Sprintf(`{"project_id":%d,"environment":"production"}`, project.ID))
		if response.Code != 400 {
			t.Fatal("direct production build allowed", response.Code)
		}
	}
	response := req(handler, "POST", "/api/builds", operator, fmt.Sprintf(`{"project_id":%d}`, project.ID))
	if response.Code != 202 {
		t.Fatal(response.Code, response.Body.String())
	}
	var result struct {
		BuildID uint `json:"build_id"`
	}
	json.Unmarshal(response.Body.Bytes(), &result)
	var original storage.Build
	api.DB.First(&original, result.BuildID)
	if original.Environment != "staging" || original.Promotion {
		t.Fatal("ordinary build did not select staging")
	}
	api.DB.Model(&original).Updates(map[string]any{"status": "success", "commit_sha": strings.Repeat("a", 40)})
	dir := filepath.Join(api.Config.Builder.ArtifactsDir, fmt.Sprint(original.ID))
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "app"), []byte("tested-stage-binary"), 0o755)
	manifest, err := storage.ArtifactManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	release := storage.Release{ProjectID: project.ID, BuildID: original.ID, ArtifactBuildID: original.ID, CommitSHA: strings.Repeat("a", 40), Environment: "staging", Status: "success", Artifacts: manifest, Targets: []storage.ReleaseTarget{{Host: "app.internal", DeployPath: "/opt/staging/app", Status: "success"}}}
	if err := api.DB.Create(&release).Error; err != nil {
		t.Fatal(err)
	}
	endpoint := fmt.Sprintf("/api/releases/%d/promote", release.ID)
	for _, token := range []string{operator, viewer} {
		if response := req(handler, "POST", endpoint, token, ""); response.Code != 403 {
			t.Fatal("promotion permission bypass", response.Code)
		}
	}
	response = req(handler, "POST", endpoint, admin, "")
	if response.Code != 202 {
		t.Fatal(response.Code, response.Body.String())
	}
	json.Unmarshal(response.Body.Bytes(), &result)
	var promoted storage.Build
	api.DB.First(&promoted, result.BuildID)
	if !promoted.Promotion || promoted.Environment != "production" || promoted.SourceReleaseID == nil || *promoted.SourceReleaseID != release.ID || promoted.CommitSHA != release.CommitSHA {
		t.Fatal("wrong promotion operation")
	}
	if response := req(handler, "POST", endpoint, admin, ""); response.Code != 202 || !strings.Contains(response.Body.String(), `"duplicate":true`) {
		t.Fatal("promotion not deduplicated", response.Code)
	}
	if response := req(handler, "POST", fmt.Sprintf("/api/builds/%d/cancel", promoted.ID), operator, ""); response.Code != 403 {
		t.Fatal("production cancellation bypass", response.Code)
	}
	if response := req(handler, "DELETE", "/api/queue", operator, ""); response.Code != 200 {
		t.Fatal(response.Code)
	}
	api.DB.First(&promoted, promoted.ID)
	if promoted.Status != "pending" {
		t.Fatal("bulk cancellation bypassed production permissions")
	}
	api.DB.Model(&promoted).Update("status", "failed")
	if response := req(handler, "POST", fmt.Sprintf("/api/builds/%d/retry", promoted.ID), operator, ""); response.Code != 403 {
		t.Fatal("production retry bypass", response.Code)
	}
	production := release
	production.ID = 0
	production.Environment = "production"
	production.BuildID = promoted.ID
	if err := api.DB.Create(&production).Error; err != nil {
		t.Fatal(err)
	}
	if response := req(handler, "POST", fmt.Sprintf("/api/releases/%d/rollback", production.ID), operator, ""); response.Code != 403 {
		t.Fatal("production rollback bypass", response.Code)
	}
	if response := req(handler, "POST", fmt.Sprintf("/api/releases/%d/promote", production.ID), admin, ""); response.Code != 409 {
		t.Fatal("production promoted as staging", response.Code)
	}
	list := fmt.Sprintf("/api/projects/%d/releases?environment=production", project.ID)
	response = req(handler, "GET", list, viewer, "")
	var page struct {
		Items []storage.Release `json:"items"`
	}
	json.Unmarshal(response.Body.Bytes(), &page)
	if response.Code != 200 || len(page.Items) != 1 || page.Items[0].ID != production.ID {
		t.Fatal("environment history mixed", response.Code)
	}
	if response := req(handler, "GET", list+"-unknown", viewer, ""); response.Code != 400 {
		t.Fatal("unknown history environment accepted")
	}
	api.DB.Model(&release).Update("status", "failed")
	if response := req(handler, "POST", endpoint, admin, ""); response.Code != 409 {
		t.Fatal("failed staging release promoted", response.Code)
	}
	api.DB.Model(&release).Update("status", "success")
	api.DB.Model(&release).Update("artifacts_expired_at", time.Now())
	if response := req(handler, "POST", endpoint, admin, ""); response.Code != 409 {
		t.Fatal("expired staging release promoted", response.Code)
	}
	api.DB.Model(&release).Update("artifacts_expired_at", nil)
	os.WriteFile(filepath.Join(dir, "app"), []byte("changed"), 0o755)
	if response := req(handler, "POST", endpoint, admin, ""); response.Code != 409 {
		t.Fatal("corrupt artifacts promoted", response.Code)
	}
	owner, ownerToken := permissionUser(t, api, storage.User{Username: "environment-owner", Role: "viewer"})
	project.OwnerID = &owner.ID
	api.DB.Save(&project)
	if response := req(handler, "POST", endpoint, operator, ""); response.Code != 404 {
		t.Fatal("private promotion exposed", response.Code)
	}
	os.WriteFile(filepath.Join(dir, "app"), []byte("tested-stage-binary"), 0o755)
	if response := req(handler, "POST", endpoint, ownerToken, ""); response.Code != 202 {
		t.Fatal("owner promotion denied", response.Code, response.Body.String())
	}
}

func TestEnvironmentSettingsValidationAndServerReferences(t *testing.T) {
	api, handler, project, admin := fixture(t)
	environmentTargets(t, api, &project)
	endpoint := fmt.Sprintf("/api/projects/%d", project.ID)
	payload, _ := json.Marshal(map[string]any{"environments": project.Environments})
	if response := req(handler, "PATCH", endpoint, admin, string(payload)); response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	serverID := project.Environments.Production.DeployTargets[0].ServerID
	if response := req(handler, "DELETE", fmt.Sprintf("/api/deploy-servers/%d", serverID), admin, ""); response.Code != 409 {
		t.Fatal("server used by environment deleted", response.Code)
	}
	for _, body := range []string{
		`{"environments":{}}`,
		`{"environments":{"staging":{"deploy_targets":[]},"production":{"deploy_targets":[]}}}`,
		`{"environments":{"staging":{"health_check":{"url":"file:///bad"},"deploy_targets":[{"server_id":1}]}}}`,
	} {
		if response := req(handler, "PATCH", endpoint, admin, body); response.Code != 400 {
			t.Fatal("invalid environment accepted", response.Code, response.Body.String())
		}
	}
	owner, ownerToken := permissionUser(t, api, storage.User{Username: "env-config-owner", Role: "viewer"})
	api.DB.Model(&project).Update("owner_id", owner.ID)
	if response := req(handler, "PATCH", fmt.Sprintf("/api/deploy-servers/%d", serverID), admin, `{"allow_personal_projects":false}`); response.Code != 409 {
		t.Fatal("catalog permissions removed despite personal environment", response.Code)
	}
	api.DB.Model(&storage.DeployServer{}).Where("id = ?", serverID).Update("allow_personal_projects", false)
	if response := req(handler, "PATCH", endpoint, ownerToken, string(payload)); response.Code != 403 {
		t.Fatal("personal environment used a forbidden server", response.Code)
	}
	if response := req(handler, "PATCH", endpoint, admin, `{"environments":null}`); response.Code != 200 {
		t.Fatal("legacy mode cannot be restored", response.Code)
	}
}
