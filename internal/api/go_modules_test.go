package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"gitea-builder/internal/storage"
)

func TestProjectGoModuleSettingsLifecycleAndPermissions(t *testing.T) {
	api, handler, project, admin := fixture(t)
	owner, ownerToken := permissionUser(t, api, storage.User{Username: "go-owner", Role: "viewer", CanCreateProjects: true})
	_, otherToken := permissionUser(t, api, storage.User{Username: "go-other", Role: "operator"})
	project.OwnerID = &owner.ID
	if err := api.DB.Save(&project).Error; err != nil {
		t.Fatal(err)
	}
	endpoint := fmt.Sprintf("/api/projects/%d", project.ID)
	const body = `{"go_proxy":"https://proxy.example.org|direct","go_no_proxy":"none","go_no_sum_db":"private.example.org/*"}`
	if response := req(handler, "PATCH", endpoint, otherToken, body); response.Code != 403 {
		t.Fatal("non-owner updated settings", response.Code)
	}
	response := req(handler, "PATCH", endpoint, ownerToken, body)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	for _, responseBody := range []string{response.Body.String(), req(handler, "GET", "/api/projects", ownerToken, "").Body.String()} {
		if !strings.Contains(responseBody, `"go_proxy":"https://proxy.example.org|direct"`) || !strings.Contains(responseBody, `"go_no_sum_db":"private.example.org/*"`) {
			t.Fatal("settings missing from API", responseBody)
		}
	}
	if response := req(handler, "PATCH", endpoint, admin, `{"build_command":"make"}`); response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var saved storage.Project
	if err := api.DB.First(&saved, project.ID).Error; err != nil || saved.GoProxy != "https://proxy.example.org|direct" || saved.GoNoProxy != "none" || saved.GoNoSumDB != "private.example.org/*" {
		t.Fatal("omitted fields changed", err, saved)
	}
	for _, invalid := range []string{`{"go_proxy":"https://user:secret@proxy.example.org"}`, `{"go_proxy":"https://proxy.example.org?token=secret"}`, `{"go_proxy":123}`, `{"go_no_proxy":"bad\npattern"}`, `{"go_no_sum_db":"bad\u0000pattern"}`} {
		response := req(handler, "PATCH", endpoint, ownerToken, invalid)
		if response.Code != 400 || strings.Contains(response.Body.String(), "secret") {
			t.Fatal("unsafe validation", response.Code, response.Body.String())
		}
	}
	var events []storage.AuditEvent
	if err := api.DB.Where("action = ? AND outcome = ?", "project.update", "success").Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"go_proxy"`) || !strings.Contains(string(encoded), `"go_no_proxy"`) || !strings.Contains(string(encoded), `"go_no_sum_db"`) || strings.Contains(string(encoded), "proxy.example.org") || strings.Contains(string(encoded), "private.example.org") {
		t.Fatal("audit must contain only field names", string(encoded))
	}
	if response := req(handler, "PATCH", endpoint, ownerToken, `{"go_proxy":"","go_no_proxy":"","go_no_sum_db":""}`); response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	if err := api.DB.First(&saved, project.ID).Error; err != nil || saved.GoProxy != "" || saved.GoNoProxy != "" || saved.GoNoSumDB != "" {
		t.Fatal("clear did not restore inheritance", err)
	}
	response = req(handler, "POST", "/api/projects", ownerToken, `{"name":"go-modules-created","repo_url":"https://example.org/repo.git","webhook_secret":"long-enough-test-secret","go_proxy":"direct","go_no_proxy":"private.example.org/*","go_no_sum_db":"private.example.org/*"}`)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var created storage.Project
	if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil || created.GoProxy != "direct" || created.GoNoProxy != "private.example.org/*" || created.GoNoSumDB != "private.example.org/*" {
		t.Fatal("create lost settings", err)
	}
}
