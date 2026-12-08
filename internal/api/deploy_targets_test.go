package api

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"gitea-builder/internal/storage"
)

func TestProjectDeployTargetsReplacement(t *testing.T) {
	for _, scenario := range []struct {
		name       string
		oldLegacy  bool
		newLegacy  bool
		newList    bool
		omit       bool
		statusCode int
	}{
		{name: "legacy to list", oldLegacy: true, newList: true, statusCode: 200},
		{name: "remove legacy proxy", oldLegacy: true, statusCode: 200},
		{name: "list to legacy", newLegacy: true, statusCode: 200},
		{name: "remove proxy list", statusCode: 200},
		{name: "omitted targets preserve legacy", oldLegacy: true, omit: true, statusCode: 200},
		{name: "omitted targets preserve list", omit: true, statusCode: 200},
		{name: "reject both formats", oldLegacy: true, newLegacy: true, newList: true, statusCode: 400},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			api, handler, project, admin := fixture(t)
			server := storage.DeployServer{Name: "app", Kind: "ssh", Host: "app.example.org", Port: 22, User: "deploy"}
			if err := api.DB.Create(&server).Error; err != nil {
				t.Fatal(err)
			}
			proxy := storage.HAProxyTarget{ServerID: server.ID, Socket: "/run/haproxy/admin.sock", Backend: "apps", Server: "app"}
			target := storage.DeployTarget{ServerID: server.ID, Artifact: "app", DeployPath: "/opt/app", ServiceName: "app"}
			original := target
			if scenario.oldLegacy {
				original.HAProxy = &proxy
			} else {
				original.HAProxyTargets = []storage.HAProxyTarget{proxy}
			}
			project.DeployTargets = []storage.DeployTarget{original}
			if err := api.DB.Save(&project).Error; err != nil {
				t.Fatal(err)
			}
			if scenario.newLegacy {
				target.HAProxy = &proxy
			}
			if scenario.newList {
				target.HAProxyTargets = []storage.HAProxyTarget{proxy}
			}
			fields := map[string]any{"name": "updated"}
			expected := []storage.DeployTarget{original}
			if !scenario.omit {
				fields["deploy_targets"] = []storage.DeployTarget{target}
				if scenario.statusCode == 200 {
					expected = []storage.DeployTarget{target}
				}
			}
			payload, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			response := req(handler, "PATCH", fmt.Sprintf("/api/projects/%d", project.ID), admin, string(payload))
			if response.Code != scenario.statusCode {
				t.Fatal(response.Code, response.Body.String())
			}
			var saved storage.Project
			if err := api.DB.First(&saved, project.ID).Error; err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(saved.DeployTargets, expected) {
				t.Fatalf("unexpected targets: got %+v, want %+v", saved.DeployTargets, expected)
			}
		})
	}
}

func TestDeployTargetsPermissionsAndCatalogReferences(t *testing.T) {
	a, h, p, admin := fixture(t)
	personal, viewer := permissionUser(t, a, storage.User{Username: "rolling-owner", Role: "developer"})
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

func TestMultipleHAProxiesAndIgnorePolicy(t *testing.T) {
	api, handler, project, admin := fixture(t)
	servers := make([]storage.DeployServer, 3)
	for index := range servers {
		servers[index] = storage.DeployServer{Name: fmt.Sprintf("multi-%d", index), Kind: "ssh", Host: fmt.Sprintf("host-%d", index), Port: 22, User: "deploy", SSHKey: "secret"}
		if err := api.DB.Create(&servers[index]).Error; err != nil {
			t.Fatal(err)
		}
	}
	target := storage.DeployTarget{ServerID: servers[0].ID, Artifact: "app", DeployPath: "/opt/app", ServiceName: "app"}
	for _, server := range servers[1:] {
		target.HAProxyTargets = append(target.HAProxyTargets, storage.HAProxyTarget{ServerID: server.ID, Socket: "/run/haproxy/admin.sock", Backend: "apps", Server: "app"})
	}
	target.HAProxyTargets[0].IgnoreErrors = new(false)
	target.HAProxyTargets[1].IgnoreErrors = new(true)
	endpoint := fmt.Sprintf("/api/projects/%d", project.ID)
	payload, _ := json.Marshal(map[string]any{"deploy_targets": []storage.DeployTarget{target}, "ignore_haproxy_errors": true})
	response := req(handler, "PATCH", endpoint, admin, string(payload))
	if response.Code != 200 || strings.Contains(response.Body.String(), "secret") {
		t.Fatal(response.Code, response.Body.String())
	}
	if err := api.DB.First(&project, project.ID).Error; err != nil {
		t.Fatal(err)
	}
	resolved, err := storage.ResolveDeployTargets(api.DB, project)
	if err != nil || len(resolved[0].Proxies) != 2 || !resolved[0].Project.IgnoreHAProxyErrors {
		t.Fatal(err, resolved)
	}
	for index, proxy := range resolved[0].Proxies {
		if proxy.Target.IgnoreErrors == nil || proxy.Target.IgnoreErrorsEnabled(true) != (index == 1) {
			t.Fatal("individual policy lost", index)
		}
	}
	invalidPolicy := strings.Replace(string(payload), `"ignore_errors":false`, `"ignore_errors":"false"`, 1)
	if response := req(handler, "PATCH", endpoint, admin, invalidPolicy); response.Code != 400 {
		t.Fatal("invalid policy accepted", response.Code)
	}
	for _, server := range servers[1:] {
		if response := req(handler, "DELETE", fmt.Sprintf("/api/deploy-servers/%d", server.ID), admin, ""); response.Code != 409 {
			t.Fatal("proxy deleted", response.Code)
		}
	}
	if response := req(handler, "PATCH", endpoint, admin, `{"name":"keep-policy"}`); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	api.DB.First(&project, project.ID)
	if !project.IgnoreHAProxyErrors {
		t.Fatal("PATCH reset policy")
	}
	response = req(handler, "PATCH", endpoint, admin, `{"ignore_haproxy_errors":false}`)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"ignore_haproxy_errors":false`) {
		t.Fatal(response.Body.String())
	}
	target.HAProxyTargets[1].Backend = "invalid\ncommand"
	payload, _ = json.Marshal(map[string]any{"deploy_targets": []storage.DeployTarget{target}})
	if response := req(handler, "PATCH", endpoint, admin, string(payload)); response.Code != 400 {
		t.Fatal("invalid second proxy accepted", response.Code)
	}
	target.HAProxyTargets[1].Backend = "apps"
	owner, ownerToken := permissionUser(t, api, storage.User{Username: "multi-owner", Role: "developer"})
	if err := api.DB.Model(&project).Update("owner_id", owner.ID).Error; err != nil {
		t.Fatal(err)
	}
	for _, server := range servers[:2] {
		api.DB.Model(&server).Update("allow_personal_projects", true)
	}
	payload, _ = json.Marshal(map[string]any{"deploy_targets": []storage.DeployTarget{target}})
	if response := req(handler, "PATCH", endpoint, ownerToken, string(payload)); response.Code != 403 {
		t.Fatal("private second proxy accepted", response.Code)
	}
	api.DB.Model(&servers[2]).Update("allow_personal_projects", true)
	target.HAProxy = &target.HAProxyTargets[0]
	payload, _ = json.Marshal(map[string]any{"deploy_targets": []storage.DeployTarget{target}})
	if response := req(handler, "PATCH", endpoint, admin, string(payload)); response.Code != 400 {
		t.Fatal("ambiguous proxy configuration accepted", response.Code)
	}
}
