package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"gitea-builder/internal/storage"
)

func TestProjectDeployCommands(t *testing.T) {
	api, handler, project, admin := fixture(t)
	url := fmt.Sprintf("/api/projects/%d", project.ID)
	valid := `{"pre_start_command":"./app prepare\nprintf ready","rollback_command":"./app undo","auto_rollback":true,"command_timeout_seconds":42}`
	response := req(handler, "PATCH", url, admin, valid)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var saved storage.Project
	if err := api.DB.First(&saved, project.ID).Error; err != nil || saved.PreStartCommand != "./app prepare\nprintf ready" || saved.RollbackCommand != "./app undo" || saved.CommandTimeoutSeconds != 42 {
		t.Fatal(saved, err)
	}
	// PATCH без полей команд сохраняет скрипты.
	if response := req(handler, "PATCH", url, admin, `{"name":"renamed"}`); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	for _, body := range []string{
		`{"rollback_command":""}`, `{"pre_start_command":""}`, `{"auto_rollback":false}`,
		`{"command_timeout_seconds":-1}`, `{"command_timeout_seconds":3601}`, `{"command_timeout_seconds":"slow"}`,
	} {
		response := req(handler, "PATCH", url, admin, body)
		if response.Code != 400 {
			t.Fatal(body, response.Code, response.Body.String())
		}
	}
	response = req(handler, "GET", "/api/projects", admin, "")
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"rollback_command":"./app undo"`) {
		t.Fatal(response.Body.String())
	}
	var events []storage.AuditEvent
	if err := api.DB.Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(events)
	if strings.Contains(string(encoded), "./app") {
		t.Fatal("scripts leaked to audit")
	}
	if response := req(handler, "PATCH", url, admin, `{"pre_start_command":"","rollback_command":"","auto_rollback":false}`); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
}

func TestTargetAndEnvironmentDeployCommands(t *testing.T) {
	api, handler, project, admin := fixture(t)
	server := storage.DeployServer{Name: "commands", Host: "example.org", User: "deploy", Port: 22, Kind: "ssh"}
	if err := api.DB.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	target := storage.DeployTarget{ServerID: server.ID, Artifact: "app", DeployPath: "/opt/app", ServiceName: "app.service", PreStartCommand: "./app prepare", RollbackCommand: "./app undo", CommandTimeoutSeconds: 900}
	url := fmt.Sprintf("/api/projects/%d", project.ID)
	patch := func(body any) int {
		encoded, _ := json.Marshal(body)
		response := req(handler, "PATCH", url, admin, string(encoded))
		return response.Code
	}
	if code := patch(map[string]any{"deploy_targets": []storage.DeployTarget{target}, "auto_rollback": false}); code != 400 {
		t.Fatal(code)
	}
	if code := patch(map[string]any{"deploy_targets": []storage.DeployTarget{target}, "auto_rollback": true}); code != 200 {
		t.Fatal(code)
	}
	environments := storage.Environments{Staging: storage.EnvironmentConfig{DeployTargets: []storage.DeployTarget{target}, AutoRollback: true}, Production: storage.EnvironmentConfig{DeployTargets: []storage.DeployTarget{target}, AutoRollback: false}}
	if code := patch(map[string]any{"environments": environments}); code != 400 {
		t.Fatal(code)
	}
	environments.Production.AutoRollback = true
	environments.Production.DeployTargets[0].PreStartCommand = "./app prepare-production"
	if code := patch(map[string]any{"environments": environments}); code != 200 {
		t.Fatal(code)
	}
	var saved storage.Project
	if err := api.DB.First(&saved, project.ID).Error; err != nil {
		t.Fatal(err)
	}
	selected, err := storage.ProjectForEnvironment(saved, "production")
	if err != nil || selected.DeployTargets[0].PreStartCommand != "./app prepare-production" {
		t.Fatal(err, selected)
	}
}
