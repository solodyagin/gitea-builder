package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"gitea-builder/internal/auth"
	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func TestZitadelLoginOnlyLinkedUsers(t *testing.T) {
	serverAPI, handler, _, _ := fixture(t)
	provider := testutil.OIDC(t)
	serverAPI.Config.Zitadel = config.Zitadel{Enabled: true, Issuer: provider.URL, ClientID: "device-client"}
	serverAPI.DeviceFlow = auth.NewDeviceFlow(serverAPI.Config.Zitadel)
	linked := storage.User{Username: "linked", Role: "viewer", ZitadelIssuer: provider.URL, ZitadelSubject: provider.Subject}
	if err := serverAPI.DB.Create(&linked).Error; err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, issuer, subject string
		status                int
	}{
		{"exact identity", provider.URL, provider.Subject, 200},
		{"wrong issuer", "https://other.example", provider.Subject, 403},
		{"unlinked", provider.URL, "different-subject", 403},
	} {
		t.Run(test.name, func(t *testing.T) {
			output := captureAuthenticationLogs(t)
			serverAPI.DB.Model(&linked).Updates(map[string]any{"zitadel_issuer": test.issuer, "zitadel_subject": test.subject})
			start := req(handler, "POST", "/api/auth/zitadel/device", "", "{}")
			if start.Code != 200 {
				t.Fatal(start.Code, start.Body.String())
			}
			if strings.Contains(start.Body.String(), "never-expose") || strings.Contains(start.Body.String(), "device_code") {
				t.Fatal("device code leaked")
			}
			var authorization auth.DeviceAuthorization
			if err := json.Unmarshal(start.Body.Bytes(), &authorization); err != nil {
				t.Fatal(err)
			}
			body := `{"flow_id":"` + authorization.FlowID + `"}`
			early := req(handler, "POST", "/api/auth/zitadel/token", "", body)
			if early.Code != 200 || !strings.Contains(early.Body.String(), "authorization_pending") {
				t.Fatal(early.Code, early.Body.String())
			}
			if len(authenticationRecords(t, output)) != 0 {
				t.Fatal("pending authorization generated a login event")
			}
			time.Sleep(5100 * time.Millisecond)
			response := req(handler, "POST", "/api/auth/zitadel/token", "", body)
			if response.Code != test.status {
				t.Fatal(response.Code, response.Body.String())
			}
			records := authenticationRecords(t, output)
			if len(records) != 1 {
				t.Fatalf("got %d authentication events, want 1", len(records))
			}
			record := records[0]
			outcome, level := "failure", "WARN"
			if test.status == 200 {
				outcome, level = "success", "INFO"
				if record.UserID != linked.ID || record.Username != linked.Username {
					t.Fatal("incorrect authenticated user")
				}
			} else if record.UserID != 0 || record.Username != "" {
				t.Fatal("unlinked identity attributed to a local user")
			}
			if record.Event != "auth.login" || record.Outcome != outcome || record.Method != "zitadel" || record.Level != level || record.RequestID != response.Header().Get("X-Request-ID") || record.IP == "" {
				t.Fatalf("unexpected event: %+v", record)
			}
			var persisted storage.AuthEvent
			if err := serverAPI.DB.Where("request_id = ?", record.RequestID).First(&persisted).Error; err != nil {
				t.Fatal(err)
			}
			if persisted.Outcome != outcome || persisted.AuthMethod != "zitadel" || persisted.Username != record.Username {
				t.Fatalf("incorrect persisted Zitadel event: %+v", persisted)
			}
			assertAuthenticationSecretsAbsent(t, output, authorization.FlowID, authorization.UserCode, "never-expose", provider.Subject)
			if test.status == 200 {
				var tokens auth.Tokens
				json.Unmarshal(response.Body.Bytes(), &tokens)
				if tokens.Access == "" || tokens.Refresh != "" {
					t.Fatal("wrong token exposure")
				}
				if len(response.Result().Cookies()) != 1 || !response.Result().Cookies()[0].HttpOnly {
					t.Fatal("missing refresh cookie")
				}
				assertAuthenticationSecretsAbsent(t, output, tokens.Access, response.Result().Cookies()[0].Value)
				me := req(handler, "GET", "/api/me", tokens.Access, "")
				if me.Code != 200 || !strings.Contains(me.Body.String(), `"role":"viewer"`) {
					t.Fatal(me.Body.String())
				}
			}
			if replay := req(handler, "POST", "/api/auth/zitadel/token", "", body); replay.Code != 404 {
				t.Fatal("replay", replay.Code)
			}
			records = authenticationRecords(t, output)
			if len(records) != 2 || records[1].Outcome != "failure" {
				t.Fatal("replayed authorization must generate a failed login event")
			}
		})
	}
	var count int64
	serverAPI.DB.Model(&storage.User{}).Count(&count)
	if count != 2 {
		t.Fatal("unlinked user auto-created", count)
	}
}

func TestZitadelBindingPermissionsAndUniqueness(t *testing.T) {
	serverAPI, handler, _, token := fixture(t)
	if response := req(handler, "POST", "/api/auth/zitadel/device", "", "{}"); response.Code != 404 {
		t.Fatal(response.Code)
	}
	serverAPI.Config.Zitadel = config.Zitadel{Enabled: true, Issuer: "https://zitadel.example", ClientID: "client"}
	response := req(handler, "POST", "/api/users", token, `{"username":"external","role":"viewer","zitadel_subject":"user-123"}`)
	if response.Code != 201 {
		t.Fatal(response.Code, response.Body.String())
	}
	var user storage.User
	json.Unmarshal(response.Body.Bytes(), &user)
	if user.ZitadelIssuer != "https://zitadel.example" || user.ZitadelSubject != "user-123" {
		t.Fatal(user)
	}
	serverAPI.Config.Zitadel.Issuer = "https://another.example"
	unchanged := req(handler, "PATCH", "/api/users/2", token, `{"zitadel_subject":"user-123","can_create_projects":true}`)
	if unchanged.Code != 200 || !strings.Contains(unchanged.Body.String(), `"zitadel_issuer":"https://zitadel.example"`) {
		t.Fatal("role edit rebound identity", unchanged.Body.String())
	}
	serverAPI.Config.Zitadel.Issuer = "https://zitadel.example"
	duplicate := req(handler, "POST", "/api/users", token, `{"username":"another","zitadel_subject":"user-123"}`)
	if duplicate.Code != 409 {
		t.Fatal("duplicate allowed", duplicate.Code)
	}
	tokens, err := serverAPI.Auth.Issue(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	forbidden := req(handler, "PATCH", "/api/users/1", tokens.Access, `{"zitadel_subject":"attacker"}`)
	if forbidden.Code != 403 {
		t.Fatal("viewer changed binding", forbidden.Code)
	}
	unbind := req(handler, "PATCH", "/api/users/2", token, `{"zitadel_subject":""}`)
	if unbind.Code != 200 {
		t.Fatal(unbind.Code, unbind.Body.String())
	}
	if me := req(handler, "GET", "/api/me", tokens.Access, ""); me.Code != 401 {
		t.Fatal("old session remained usable", me.Code)
	}
	if login := req(handler, "POST", "/api/auth/login", "", `{"username":"external","password":""}`); login.Code != 401 {
		t.Fatal("passwordless local login allowed")
	}
}
