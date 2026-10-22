package api

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"gitea-builder/internal/storage"
)

func TestDeployServerCatalogAndProjectBinding(t *testing.T) {
	a, h, p, admin := fixture(t)
	_, viewer := permissionUser(t, a, storage.User{Username: "creator", Role: "viewer", CanCreateProjects: true})
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, _ := ssh.MarshalPrivateKey(priv, "test")
	key := string(pem.EncodeToMemory(block))
	data, _ := json.Marshal(map[string]any{"name": "Staging", "host": "deploy.example.org", "port": 2222, "user": "deploy", "ssh_key": key})
	for _, method := range []string{"POST", "PATCH", "DELETE"} {
		endpoint := "/api/deploy-servers"
		if method != "POST" {
			endpoint += "/1"
		}
		if w := req(h, method, endpoint, viewer, string(data)); w.Code != 403 {
			t.Fatal("catalog write bypass", method, w.Code)
		}
	}
	w := req(h, "POST", "/api/deploy-servers", admin, string(data))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "PRIVATE KEY") || strings.Contains(w.Body.String(), "ssh_key") {
		t.Fatal("key leaked")
	}
	var s storage.DeployServer
	json.Unmarshal(w.Body.Bytes(), &s)
	a.DB.First(&s, s.ID)
	if s.SSHKey == key {
		t.Fatal("key stored as plaintext")
	}
	plain, err := storage.Decrypt(a.Config.SecretKey, s.SSHKey)
	if err != nil || plain != key {
		t.Fatal("encrypted key unusable")
	}
	old := s.SSHKey
	endpoint := fmt.Sprintf("/api/deploy-servers/%d", s.ID)
	if req(h, "PATCH", endpoint, admin, `{"name":"Renamed","ssh_key":""}`).Code != 200 {
		t.Fatal("blank key update")
	}
	a.DB.First(&s, s.ID)
	if s.SSHKey != old {
		t.Fatal("blank key erased key")
	}
	for _, body := range []string{`{"port":70000}`, `{"ssh_key":"bad"}`, `{"host":"ssh://host"}`, `{"host_key":"bad"}`} {
		if req(h, "PATCH", endpoint, admin, body).Code != 400 {
			t.Fatal("invalid server accepted", body)
		}
	}
	if strings.Contains(req(h, "GET", "/api/deploy-servers", viewer, "").Body.String(), "Renamed") {
		t.Fatal("private server catalog leak")
	}
	payload := fmt.Sprintf(`{"deploy_server_id":%d,"deploy_host":"attacker.example.org","deploy_user":"wrong","deploy_path":"/opt/app","service_name":"app.service"}`, s.ID)
	w = req(h, "PATCH", fmt.Sprintf("/api/projects/%d", p.ID), admin, payload)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	a.DB.First(&p, p.ID)
	if p.DeployHost != "" || p.SSHKey != "" {
		t.Fatal("inline credentials not cleared")
	}
	if err := storage.ResolveDeployServer(a.DB, &p); err != nil {
		t.Fatal(err)
	}
	if p.DeployHost != s.Host || p.DeployPort != 2222 || p.DeployUser != "deploy" || p.SSHKey != old {
		t.Fatal("selected server not resolved")
	}
	if req(h, "DELETE", endpoint, admin, "").Code != 409 {
		t.Fatal("referenced server deleted")
	}
	private := fmt.Sprintf(`{"name":"personal","repo_url":"https://example.org/repo","webhook_secret":"0123456789012345","deploy_server_id":%d,"deploy_path":"/opt/app","service_name":"app.service"}`, s.ID)
	if req(h, "POST", "/api/projects", viewer, private).Code != 403 {
		t.Fatal("restricted server attached to personal project")
	}
	if req(h, "PATCH", endpoint, admin, `{"allow_personal_projects":true}`).Code != 200 {
		t.Fatal("cannot share server")
	}
	if !strings.Contains(req(h, "GET", "/api/deploy-servers", viewer, "").Body.String(), "Renamed") {
		t.Fatal("shared server missing")
	}
	w = req(h, "POST", "/api/projects", viewer, private)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if req(h, "PATCH", endpoint, admin, `{"allow_personal_projects":false}`).Code != 409 {
		t.Fatal("allowed removal while personal project uses server")
	}
	var personal storage.Project
	json.Unmarshal(w.Body.Bytes(), &personal)
	if req(h, "DELETE", fmt.Sprintf("/api/projects/%d", personal.ID), viewer, "").Code != 204 {
		t.Fatal("personal deletion")
	}
	if req(h, "PATCH", fmt.Sprintf("/api/projects/%d", p.ID), admin, `{"deploy_server_id":null}`).Code != 200 {
		t.Fatal("detach server")
	}
	if req(h, "DELETE", endpoint, admin, "").Code != 204 {
		t.Fatal("unused server deletion")
	}
}
