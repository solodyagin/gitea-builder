package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitea-builder/internal/storage"
)

func issuePublicationToken(t *testing.T, handler http.Handler, base, user string) string {
	t.Helper()
	response := req(handler, "POST", base+"/publication/token", user, "")
	var result struct {
		Token string `json:"token"`
	}
	if response.Code != 200 || response.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(response.Body.Bytes(), &result) != nil || len(result.Token) != 64 {
		t.Fatal("token issuance failed", response.Code)
	}
	return result.Token
}

func TestPublicationAccess(t *testing.T) {
	server, handler, build, admin, directory := artifactFixture(t)
	base := fmt.Sprintf("/api/projects/%d", build.ProjectID)
	settings := base + "/publication"
	latest := base + "/artifacts/latest"
	const body = `{"enabled":true,"path":"app"}`
	_, viewer := permissionUser(t, server, storage.User{Username: "viewer", Role: "viewer"})
	for _, method := range []string{"GET", "PUT", "POST", "DELETE"} {
		endpoint := settings
		if method == "POST" || method == "DELETE" {
			endpoint += "/token"
		}
		if response := req(handler, method, endpoint, viewer, body); response.Code != 403 {
			t.Fatal(method, response.Code)
		}
	}
	owner, ownerToken := permissionUser(t, server, storage.User{Username: "owner", Role: "developer"})
	if err := server.DB.Model(&storage.Project{}).Where("id = ?", build.ProjectID).Update("owner_id", owner.ID).Error; err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{`{"enabled":true}`, `{"path":"../app"}`, `{"path":"/app"}`, `{"path":"app","environment":"production"}`} {
		if response := req(handler, "PUT", settings, ownerToken, invalid); response.Code != 400 {
			t.Fatal(response.Code)
		}
	}
	if response := req(handler, "PUT", settings, ownerToken, body); response.Code != 204 {
		t.Fatal(response.Code)
	}
	token := issuePublicationToken(t, handler, base, admin)
	response := req(handler, "GET", settings, ownerToken, "")
	if response.Code != 200 || strings.Contains(response.Body.String(), token) || strings.Contains(response.Body.String(), publicationDigest(token)) || !strings.Contains(response.Body.String(), `"has_token":true`) {
		t.Fatal("unsafe or missing settings")
	}
	for _, invalid := range []string{"", admin, strings.Repeat("x", 64)} {
		if response := req(handler, "GET", latest, invalid, ""); response.Code != 401 {
			t.Fatal(response.Code)
		}
	}
	other := storage.Project{Name: "other", RepoURL: "https://example.com/other.git"}
	if err := server.DB.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	otherBase := fmt.Sprintf("/api/projects/%d", other.ID)
	if response := req(handler, "PUT", otherBase+"/publication", admin, body); response.Code != 204 {
		t.Fatal(response.Code)
	}
	otherToken := issuePublicationToken(t, handler, otherBase, admin)
	if req(handler, "GET", latest, otherToken, "").Code != 401 || req(handler, "GET", settings, token, "").Code != 401 {
		t.Fatal("token scope")
	}
	response = req(handler, "GET", latest+"?path=empty", token, "")
	if response.Code != 200 || response.Body.String() != "binary\x00data" || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(response.Code)
	}
	response = req(handler, "HEAD", latest, token, "")
	if response.Code != 200 || response.Body.Len() != 0 || response.Header().Get("Content-Length") != "11" {
		t.Fatal(response.Code, response.Header())
	}
	next := issuePublicationToken(t, handler, base, ownerToken)
	if req(handler, "GET", latest, token, "").Code != 401 || req(handler, "GET", latest, next, "").Code != 200 {
		t.Fatal("rotation")
	}
	if err := os.Symlink("app", filepath.Join(directory, "link")); err != nil {
		t.Fatal(err)
	}
	if req(handler, "GET", latest, next, "").Code != 409 {
		t.Fatal("unsafe directory")
	}
	if req(handler, "PUT", settings, admin, `{"enabled":false}`).Code != 204 || req(handler, "GET", latest, next, "").Code != 401 {
		t.Fatal("disable")
	}
	if req(handler, "PUT", settings, admin, body).Code != 204 || req(handler, "DELETE", settings+"/token", ownerToken, "").Code != 204 || req(handler, "GET", latest, next, "").Code != 401 {
		t.Fatal("revocation")
	}
	var count int64
	if err := server.DB.Model(&storage.AuditEvent{}).Where("action LIKE ? AND outcome = ?", "publication.%", "success").Count(&count).Error; err != nil || count != 8 {
		t.Fatal(count, err)
	}
}

func TestPublicationLatest(t *testing.T) {
	server, handler, source, admin, directory := artifactFixture(t)
	base := fmt.Sprintf("/api/projects/%d", source.ProjectID)
	if req(handler, "PUT", base+"/publication", admin, `{"enabled":true,"path":"app"}`).Code != 204 {
		t.Fatal("settings")
	}
	token := issuePublicationToken(t, handler, base, admin)
	check := func(code int, content string) {
		t.Helper()
		response := req(handler, "GET", base+"/artifacts/latest", token, "")
		if response.Code != code || (code == 200 && response.Body.String() != content) {
			t.Fatal(response.Code, response.Body.String())
		}
	}
	if err := server.DB.Model(&storage.Project{}).Where("id = ?", source.ProjectID).Update("name", "renamed").Error; err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"failed", "running", "cancelled"} {
		if err := server.DB.Create(&storage.Build{ProjectID: source.ProjectID, Status: status, Priority: "normal"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	check(200, "binary\x00data")
	now := time.Now().UTC()
	newer := storage.Build{ProjectID: source.ProjectID, Status: "success", Priority: "normal", FinishedAt: &now, Steps: []storage.Step{{Name: "collect", Status: "success"}}}
	if err := server.DB.Create(&newer).Error; err != nil {
		t.Fatal(err)
	}
	check(404, "")
	folder := filepath.Join(filepath.Dir(directory), fmt.Sprint(newer.ID))
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "app"), []byte("updated"), 0o600); err != nil {
		t.Fatal(err)
	}
	earlier := now.Add(-time.Hour)
	outOfOrder := storage.Build{ProjectID: source.ProjectID, Status: "success", Priority: "normal", FinishedAt: &earlier}
	if err := server.DB.Create(&outOfOrder).Error; err != nil {
		t.Fatal(err)
	}
	check(200, "updated")
	release := storage.Release{ProjectID: source.ProjectID, BuildID: source.ID, ArtifactBuildID: source.ID, Status: "success", Artifacts: []storage.Artifact{}, Targets: []storage.ReleaseTarget{}}
	if err := server.DB.Create(&release).Error; err != nil {
		t.Fatal(err)
	}
	rollback := storage.Build{ProjectID: source.ProjectID, SourceReleaseID: &release.ID, Status: "success", Priority: "normal", FinishedAt: &now}
	if err := server.DB.Create(&rollback).Error; err != nil {
		t.Fatal(err)
	}
	check(200, "binary\x00data")
	if err := server.DB.Model(&storage.Project{}).Where("id = ?", source.ProjectID).Update("environments", "{}").Error; err != nil {
		t.Fatal(err)
	}
	check(401, "")
	if req(handler, "PUT", base+"/publication", admin, `{"enabled":true,"environment":"production","path":"app"}`).Code != 204 {
		t.Fatal("environment")
	}
	check(404, "")
	promotion := storage.Build{ProjectID: source.ProjectID, SourceReleaseID: &release.ID, Promotion: true, Environment: "production", Status: "success", Priority: "normal", FinishedAt: &now}
	if err := server.DB.Create(&promotion).Error; err != nil {
		t.Fatal(err)
	}
	check(200, "binary\x00data")
}

func TestRemovedUpdatePublicationRoutes(t *testing.T) {
	_, handler, build, admin, _ := artifactFixture(t)
	base := fmt.Sprintf("/api/projects/%d", build.ProjectID)
	type route struct {
		method string
		path   string
		token  string
	}
	cases := []route{
		{http.MethodGet, "/update-publication", admin},
		{http.MethodPut, "/update-publication", admin},
		{http.MethodPost, "/update-publication/key", admin},
		{http.MethodGet, "/update-publication/public-key", admin},
	}
	for _, path := range []string{
		"/updates/linux-amd64/latest.manifest.json",
		"/updates/linux-amd64/latest.manifest.json.ed25519",
		"/updates/windows-amd64/binaries/" + strings.Repeat("a", 64),
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			cases = append(cases, route{method, path, ""})
		}
	}
	for _, test := range cases {
		if response := req(handler, test.method, base+test.path, test.token, ""); response.Code != http.StatusNotFound {
			t.Errorf("%s %s: status %d", test.method, test.path, response.Code)
		}
	}
}
