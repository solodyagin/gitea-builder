package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"gitea-builder/internal/storage"
)

func TestDeployTargetsPermissionsAndCatalogReferences(t *testing.T) {
	a, h, p, admin := fixture(t)
	personal, viewer := permissionUser(t, a, storage.User{Username: "rolling-owner", Role: "viewer", CanCreateProjects: true})
	servers := []storage.DeployServer{
		{Name: "app", Kind: "ssh", Host: "app.example.org", Port: 22, User: "deploy", SSHKey: "encrypted", AllowPersonalProjects: true},
		{Name: "proxy", Kind: "ssh", Host: "proxy.example.org", Port: 22, User: "deploy", SSHKey: "encrypted"},
	}
	for i := range servers {
		if err := a.DB.Create(&servers[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	target := storage.DeployTarget{ServerID: servers[0].ID, Artifact: "myapp", DeployPath: "/opt/myapp-3001", ServiceName: "myapp@3001.service", HAProxy: &storage.HAProxyTarget{ServerID: servers[1].ID, Socket: "/run/haproxy/admin.sock", Backend: "apps", Server: "app1"}}
	payload := func(ts []storage.DeployTarget) string {
		b, _ := json.Marshal(map[string]any{"deploy_targets": ts})
		return string(b)
	}
	endpoint := fmt.Sprintf("/api/projects/%d", p.ID)
	w := req(h, "PATCH", endpoint, admin, payload([]storage.DeployTarget{target}))
	if w.Code != 200 || strings.Contains(w.Body.String(), "encrypted") {
		t.Fatal(w.Code, w.Body.String())
	}
	var saved storage.Project
	a.DB.First(&saved, p.ID)
	if len(saved.DeployTargets) != 1 || saved.DeployTargets[0].ServiceName != target.ServiceName {
		t.Fatal("targets not persisted", saved)
	}
	resolved, err := storage.ResolveDeployTargets(a.DB, saved)
	if err != nil || resolved[0].Proxy.DeployHost != servers[1].Host || resolved[0].Project.SSHKey != "encrypted" {
		t.Fatal("resolution", err)
	}
	for _, s := range servers {
		if w := req(h, "DELETE", fmt.Sprintf("/api/deploy-servers/%d", s.ID), admin, ""); w.Code != 409 {
			t.Fatal("referenced server deleted", w.Code)
		}
	}
	if w := req(h, "PATCH", fmt.Sprintf("/api/deploy-servers/%d", servers[1].ID), admin, `{"allow_personal_projects":true}`); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	p.OwnerID = &personal.ID
	a.DB.Model(&p).Update("owner_id", personal.ID)
	if w := req(h, "PATCH", fmt.Sprintf("/api/deploy-servers/%d", servers[1].ID), admin, `{"allow_personal_projects":false}`); w.Code != 409 {
		t.Fatal("proxy restrictions bypassed", w.Code)
	}
	a.DB.Model(&servers[1]).Update("allow_personal_projects", false)
	if w := req(h, "PATCH", endpoint, viewer, payload([]storage.DeployTarget{target})); w.Code != 403 {
		t.Fatal("private proxy usable", w.Code, w.Body.String())
	}
	a.DB.Model(&servers[1]).Update("allow_personal_projects", true)
	invalid := []storage.DeployTarget{target}
	for _, artifact := range []string{"../myapp", "/opt/myapp", "a/../../b", "a\nset server"} {
		invalid[0].Artifact = artifact
		if w := req(h, "PATCH", endpoint, viewer, payload(invalid)); w.Code != 400 {
			t.Fatal("invalid artifact accepted", artifact, w.Code)
		}
	}
	invalid[0] = target
	copyProxy := *target.HAProxy
	invalid[0].HAProxy = &copyProxy
	for _, backend := range []string{"apps;set server x/y state ready", "apps\nshutdown sessions server x/y"} {
		copyProxy.Backend = backend
		if w := req(h, "PATCH", endpoint, viewer, payload(invalid)); w.Code != 400 {
			t.Fatal("CLI injection", w.Code)
		}
	}
	if w := req(h, "PATCH", endpoint, viewer, payload(nil)); w.Code != 200 {
		t.Fatal("cannot clear targets", w.Body.String())
	}
	if w := req(h, "DELETE", fmt.Sprintf("/api/deploy-servers/%d", servers[1].ID), admin, ""); w.Code != 204 {
		t.Fatal("detached proxy not deletable", w.Code)
	}
}
