package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"gitea-builder/internal/storage"
)

func TestProjectGitCredentialsLifecycleAndPermissions(t *testing.T) {
	api, handler, project, admin := fixture(t)
	owner, ownerToken := permissionUser(t, api, storage.User{Username: "git-owner", Role: "developer"})
	_, otherToken := permissionUser(t, api, storage.User{Username: "git-other", Role: "developer"})
	project.OwnerID = &owner.ID
	if err := api.DB.Save(&project).Error; err != nil {
		t.Fatal(err)
	}
	endpoint := fmt.Sprintf("/api/projects/%d", project.ID)
	const token = "test-git-token-with-$&-characters"
	body := `{"git_username":"git-owner","git_token":"` + token + `"}`
	if response := req(handler, "PATCH", endpoint, otherToken, body); response.Code != 403 {
		t.Fatal("non-owner replaced credentials", response.Code)
	}
	response := req(handler, "PATCH", endpoint, ownerToken, body)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var result map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result["git_credentials_configured"] != true {
		t.Fatal("missing configured state")
	}
	var saved storage.Project
	if err := api.DB.First(&saved, project.ID).Error; err != nil {
		t.Fatal(err)
	}
	original := saved.GitCredentials
	if original == "" || strings.Contains(original, token) {
		t.Fatal("credentials are not encrypted")
	}
	credentials, err := storage.OpenGitCredentials(api.Config.SecretKey, saved)
	if err != nil || credentials.Token != token {
		t.Fatal("stored credentials invalid")
	}
	for _, output := range []string{response.Body.String(), req(handler, "GET", "/api/projects", ownerToken, "").Body.String()} {
		if strings.Contains(output, token) || strings.Contains(output, original) || strings.Contains(output, `"git_username"`) || strings.Contains(output, `"git_token"`) {
			t.Fatal("credentials returned by API")
		}
	}
	response = req(handler, "PATCH", endpoint, ownerToken, `{"git_username":"","git_token":"","build_command":"make"}`)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	api.DB.First(&saved, project.ID)
	if saved.GitCredentials != original {
		t.Fatal("empty fields changed existing credentials")
	}
	for _, invalid := range []string{
		`{"repo_url":"https://other.example.org/private.git"}`,
		`{"git_username":"replacement"}`,
		`{"git_token":"token-without-user"}`,
		`{"git_username":"git","git_token":"bad\nvalue"}`,
		`{"git_credentials_configured":false}`,
		`{"git_credentials":"forged"}`,
		`{"clear_git_credentials":true,"git_token":"contradictory"}`,
		`{"git_token":123}`,
	} {
		if response := req(handler, "PATCH", endpoint, ownerToken, invalid); response.Code != 400 {
			t.Fatal("invalid credential update accepted", invalid, response.Code)
		}
		api.DB.First(&saved, project.ID)
		if saved.GitCredentials != original || saved.RepoURL != project.RepoURL {
			t.Fatal("rejected update changed saved project")
		}
	}
	response = req(handler, "PATCH", endpoint, admin, `{"repo_url":"https://other.example.org/private.git","git_username":"new-user","git_token":"new-test-token"}`)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	api.DB.First(&saved, project.ID)
	credentials, err = storage.OpenGitCredentials(api.Config.SecretKey, saved)
	if err != nil || credentials.Username != "new-user" || credentials.Token != "new-test-token" {
		t.Fatal("credential rotation failed")
	}
	response = req(handler, "PATCH", endpoint, ownerToken, `{"clear_git_credentials":true,"repo_url":"https://public.example.org/repo.git"}`)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"git_credentials_configured":false`) {
		t.Fatal(response.Code, response.Body.String())
	}
	api.DB.First(&saved, project.ID)
	if saved.GitCredentials != "" {
		t.Fatal("credentials not cleared")
	}
}

func TestCreatePrivateProject(t *testing.T) {
	api, handler, _, admin := fixture(t)
	response := req(handler, "POST", "/api/projects", admin, `{"name":"private-git","repo_url":"https://example.org/private.git","webhook_secret":"long-test-webhook-secret","git_username":"git","git_token":"test-private-token"}`)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var project storage.Project
	if err := api.DB.Where("name = ?", "private-git").First(&project).Error; err != nil || project.GitCredentials == "" {
		t.Fatal("create did not save credentials", err)
	}
}

func TestProjectBuildGitAuthorization(t *testing.T) {
	api, handler, project, admin := fixture(t)
	owner, ownerToken := permissionUser(t, api, storage.User{Username: "build-git-owner", Role: "developer"})
	_, otherToken := permissionUser(t, api, storage.User{Username: "build-git-other", Role: "developer"})
	project.OwnerID = &owner.ID
	if err := api.DB.Save(&project).Error; err != nil {
		t.Fatal(err)
	}
	endpoint := fmt.Sprintf("/api/projects/%d", project.ID)
	for _, body := range []string{
		`{"allow_git_credentials_in_build":true}`,
		`{"allow_git_credentials_in_build":null}`,
		`{"allow_git_credentials_in_build":"true"}`,
		`{"allow_git_credentials_in_build":1}`,
	} {
		if response := req(handler, "PATCH", endpoint, ownerToken, body); response.Code != 400 {
			t.Fatalf("accepted invalid authorization: %s: %d", body, response.Code)
		}
	}
	for _, body := range []string{`{"allow_git_credentials_in_build":true}`, `{"allow_git_credentials_in_build":false}`} {
		if response := req(handler, "PATCH", endpoint, otherToken, body); response.Code != 403 {
			t.Fatalf("non-owner changed authorization: %d", response.Code)
		}
	}
	for _, scenario := range []struct {
		body    string
		token   string
		allowed bool
	}{
		{`{"git_username":"git-user","git_token":"git-build-test-token","allow_git_credentials_in_build":true}`, ownerToken, true},
		{`{"name":"renamed"}`, ownerToken, true},
		{`{"git_username":"new-user","git_token":"rotated-build-token"}`, ownerToken, true},
		{`{"allow_git_credentials_in_build":false}`, admin, false},
		{`{"allow_git_credentials_in_build":true}`, ownerToken, true},
		{`{"clear_git_credentials":true}`, ownerToken, false},
	} {
		response := req(handler, "PATCH", endpoint, scenario.token, scenario.body)
		if response.Code != 200 {
			t.Fatalf("update %s: %d %s", scenario.body, response.Code, response.Body)
		}
		var saved storage.Project
		if err := api.DB.First(&saved, project.ID).Error; err != nil || saved.AllowGitCredentialsInBuild != scenario.allowed {
			t.Fatalf("authorization not saved: %v", err)
		}
		var result map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result["allow_git_credentials_in_build"] != scenario.allowed {
			t.Fatalf("authorization missing from response: %s", response.Body)
		}
		for _, output := range []string{response.Body.String(), req(handler, "GET", "/api/projects", ownerToken, "").Body.String(), req(handler, "GET", "/api/audit-events", admin, "").Body.String()} {
			if strings.Contains(output, "git-build-test-token") || strings.Contains(output, "rotated-build-token") || (saved.GitCredentials != "" && strings.Contains(output, saved.GitCredentials)) {
				t.Fatal("credentials disclosed")
			}
		}
	}
	response := req(handler, "POST", "/api/projects", ownerToken, `{"name":"build-git-create","repo_url":"https://example.org/repo.git","webhook_secret":"long-build-webhook-secret","git_username":"git","git_token":"create-build-token","allow_git_credentials_in_build":true}`)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"allow_git_credentials_in_build":true`) {
		t.Fatalf("create with authorization: %d %s", response.Code, response.Body)
	}
}
