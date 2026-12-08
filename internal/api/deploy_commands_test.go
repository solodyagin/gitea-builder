package api

import (
	"encoding/json"
	"fmt"
	"testing"

	"gitea-builder/internal/storage"
)

func TestProjectRejectsSingleSSHConfiguration(t *testing.T) {
	api, handler, project, admin := fixture(t)
	url := fmt.Sprintf("/api/projects/%d", project.ID)
	for _, field := range []string{"deploy_host", "deploy_port", "deploy_user", "ssh_key", "service_name", "rootless", "pre_start_command", "rollback_command", "command_timeout_seconds"} {
		for _, method := range []string{"POST", "PATCH"} {
			endpoint := url
			if method == "POST" {
				endpoint = "/api/projects"
			}
			response := req(handler, method, endpoint, admin, fmt.Sprintf(`{"%s":null}`, field))
			if response.Code != 400 {
				t.Fatal(field, method, response.Code, response.Body.String())
			}
		}
	}
	var saved storage.Project
	if err := api.DB.First(&saved, project.ID).Error; err != nil || saved.DeployHost != "" || saved.SSHKey != "" {
		t.Fatal("rejected request changed project", err)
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

func TestProjectSingleSSHServerBindingRejected(t *testing.T) {
	api, handler, project, admin := fixture(t)
	server := storage.DeployServer{Name: "legacy", Kind: "ssh", Host: "example.org", Port: 22, User: "deploy"}
	if err := api.DB.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"POST", "PATCH"} {
		endpoint := "/api/projects"
		if method == "PATCH" {
			endpoint = fmt.Sprintf("/api/projects/%d", project.ID)
		}
		response := req(handler, method, endpoint, admin, fmt.Sprintf(`{"name":"single","repo_url":"https://example.org/repo","webhook_secret":"0123456789012345","deploy_server_id":%d}`, server.ID))
		if response.Code != 400 {
			t.Fatal(method, response.Code, response.Body.String())
		}
	}
	// Явное отключение очищает прежние реквизиты и команды без удаления проекта.
	project.DeployHost, project.DeployUser, project.SSHKey = "legacy", "deploy", "encrypted"
	project.PreStartCommand, project.RollbackCommand = "prepare", "undo"
	if err := api.DB.Save(&project).Error; err != nil {
		t.Fatal(err)
	}
	response := req(handler, "PATCH", fmt.Sprintf("/api/projects/%d", project.ID), admin, `{"deploy_targets":[],"deploy_server_id":null}`)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var saved storage.Project
	if err := api.DB.First(&saved, project.ID).Error; err != nil || saved.DeployHost != "" || saved.DeployUser != "" || saved.SSHKey != "" || saved.PreStartCommand != "" || saved.RollbackCommand != "" {
		t.Fatal("single SSH configuration retained", err)
	}
}
