package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"gitea-builder/internal/storage"
)

func TestS3DestinationPermissionsAndSecrets(t *testing.T) {
	a, h, p, admin := fixture(t)
	_, viewer := permissionUser(t, a, storage.User{Username: "s3-owner", Role: "viewer", CanCreateProjects: true})
	payload := `{"kind":"s3","name":"S3 artifacts","s3_bucket":"my-bucket","s3_region":"us-east-1","s3_endpoint":"https://s3.example.org","s3_path_style":true,"s3_access_key":"access-value","s3_secret_key":"secret-value","s3_session_token":"token-value"}`
	if req(h, "POST", "/api/deploy-servers", viewer, payload).Code != 403 {
		t.Fatal("non-admin added credentials")
	}
	w := req(h, "POST", "/api/deploy-servers", admin, payload)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "-value") || strings.Contains(w.Body.String(), "s3_secret_key") {
		t.Fatal("secret exposed")
	}
	var s storage.DeployServer
	json.Unmarshal(w.Body.Bytes(), &s)
	a.DB.First(&s, s.ID)
	for _, cipher := range []string{s.S3AccessKey, s.S3SecretKey, s.S3SessionToken} {
		plain, err := storage.Decrypt(a.Config.SecretKey, cipher)
		if err != nil || plain == cipher {
			t.Fatal("not encrypted")
		}
	}
	endpoint := fmt.Sprintf("/api/deploy-servers/%d", s.ID)
	if req(h, "PATCH", endpoint, admin, `{"s3_secret_key":"","name":"renamed"}`).Code != 200 {
		t.Fatal("partial update failed")
	}
	var updated storage.DeployServer
	a.DB.First(&updated, s.ID)
	if updated.S3SecretKey != s.S3SecretKey || updated.S3SessionToken != s.S3SessionToken {
		t.Fatal("lost stored credentials")
	}
	if req(h, "PATCH", endpoint, admin, `{"s3_session_token":""}`).Code != 200 {
		t.Fatal("cannot clear token")
	}
	if req(h, "PATCH", endpoint, admin, `{"kind":"ssh"}`).Code != 400 {
		t.Fatal("changed destination type")
	}
	for _, bad := range []string{`{"s3_endpoint":"http://user:pass@example.org"}`, `{"s3_bucket":"../bad"}`, `{"s3_region":""}`} {
		if req(h, "PATCH", endpoint, admin, bad).Code != 400 {
			t.Fatal("invalid destination accepted", bad)
		}
	}
	projectEndpoint := fmt.Sprintf("/api/projects/%d", p.ID)
	if w = req(h, "PATCH", projectEndpoint, admin, fmt.Sprintf(`{"deploy_server_id":%d,"deploy_path":"site/v1/","service_name":""}`, s.ID)); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if req(h, "PATCH", projectEndpoint, admin, `{"deploy_path":"../escape"}`).Code != 400 {
		t.Fatal("bad prefix accepted")
	}
	a.DB.First(&p, p.ID)
	if err := storage.ResolveDeployServer(a.DB, &p); err != nil || p.S3Target == nil || p.DeployHost != "" {
		t.Fatal("S3 resolution failed", err)
	}
	personal := fmt.Sprintf(`{"name":"s3 private","repo_url":"https://example.org/repo","webhook_secret":"0123456789012345","deploy_server_id":%d}`, s.ID)
	if req(h, "POST", "/api/projects", viewer, personal).Code != 403 {
		t.Fatal("private project permission bypass")
	}
	if req(h, "PATCH", endpoint, admin, `{"allow_personal_projects":true}`).Code != 200 {
		t.Fatal("sharing failed")
	}
	if req(h, "POST", "/api/projects", viewer, personal).Code != 200 {
		t.Fatal("allowed S3 project failed")
	}
	if req(h, "DELETE", endpoint, admin, "").Code != 409 {
		t.Fatal("deleted referenced destination")
	}
}
