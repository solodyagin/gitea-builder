package api

import (
	"encoding/json"
	"testing"

	"gitea-builder/internal/storage"
)

func TestThemePreference(t *testing.T) {
	server, handler, _, admin := fixture(t)
	viewer := storage.User{Username: "theme-viewer", Role: "viewer", ZitadelSubject: "external-viewer"}
	if err := server.DB.Create(&viewer).Error; err != nil {
		t.Fatal(err)
	}
	token, err := server.Auth.Issue(viewer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if response := req(handler, "PUT", "/api/me/theme", "", `{"theme":"dark"}`); response.Code != 401 {
		t.Fatal(response.Code)
	}
	for _, body := range []string{`{}`, `{"theme":null}`, `{"theme":""}`, `{"theme":"invalid"}`, `{"theme":true}`} {
		if response := req(handler, "PUT", "/api/me/theme", token.Access, body); response.Code != 400 {
			t.Fatal(body, response.Code)
		}
	}
	for _, theme := range []string{"dark", "light"} {
		response := req(handler, "PUT", "/api/me/theme", token.Access, `{"theme":"`+theme+`","id":1,"role":"admin"}`)
		if response.Code != 200 {
			t.Fatal(response.Code, response.Body.String())
		}
		response = req(handler, "GET", "/api/me", token.Access, "")
		var current storage.User
		if err := json.Unmarshal(response.Body.Bytes(), &current); err != nil {
			t.Fatal(err)
		}
		if current.Theme != theme || current.Role != "viewer" {
			t.Fatalf("unexpected user: %+v", current)
		}
	}
	response := req(handler, "GET", "/api/me", admin, "")
	var current storage.User
	if err := json.Unmarshal(response.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	if current.Theme != "" {
		t.Fatal("another user's theme changed")
	}
}
