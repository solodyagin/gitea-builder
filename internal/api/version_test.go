package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"gitea-builder/internal/buildinfo"
)

func TestVersion(t *testing.T) {
	_, handler, _, token := fixture(t)
	response := req(handler, http.MethodGet, "/api/version", "", "")
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status: %d", response.Code)
	}
	response = req(handler, http.MethodGet, "/api/version", token, "")
	var body struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || body.Version != buildinfo.Version() || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected version response: %d %s %v", response.Code, response.Body.String(), response.Header())
	}
}
