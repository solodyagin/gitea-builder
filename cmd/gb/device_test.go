package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDeviceLoginStoresLocalSession(t *testing.T) {
	oldCLI, oldSession := cli, sess
	t.Cleanup(func() { cli = oldCLI; sess = oldSession })
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	provider := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/auth/zitadel/device":
			json.NewEncoder(writer).Encode(map[string]any{"flow_id": "test-flow", "user_code": "TEST-CODE", "verification_uri": "https://identity.example/device", "expires_in": 30, "interval": 0})
		case "/api/auth/zitadel/token":
			var body map[string]string
			json.NewDecoder(request.Body).Decode(&body)
			if body["flow_id"] != "test-flow" {
				t.Error("missing flow ID")
			}
			http.SetCookie(writer, &http.Cookie{Name: "gb_refresh", Value: "local-refresh"})
			json.NewEncoder(writer).Encode(map[string]string{"access_token": "local-access"})
		default:
			writer.WriteHeader(404)
		}
	}))
	defer provider.Close()
	cli.URL = provider.URL
	if err := deviceLogin(); err != nil {
		t.Fatal(err)
	}
	if sess.Access != "local-access" || sess.Refresh != "local-refresh" || sess.URL != provider.URL {
		t.Fatal("wrong session")
	}
	data, err := os.ReadFile(sessionPath())
	if err != nil {
		t.Fatal(err)
	}
	var saved session
	if err := json.Unmarshal(data, &saved); err != nil || saved != sess {
		t.Fatal("session not persisted", err)
	}
	info, err := os.Stat(filepath.Clean(sessionPath()))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("insecure session file", err)
	}
}
