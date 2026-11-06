package api

import (
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
)

func TestPWAStaticFiles(t *testing.T) {
	serverAPI, _, _, _ := fixture(t)
	files := fstest.MapFS{
		"index.html":           {Data: []byte("<html>SPA</html>")},
		"offline.html":         {Data: []byte("<html>offline</html>")},
		"sw.js":                {Data: []byte("// worker")},
		"manifest.webmanifest": {Data: []byte(`{"name":"Gitea Builder"}`)},
	}
	handler := serverAPI.Router(files)
	for _, test := range []struct{ path, contentType string }{
		{"/", "text/html"},
		{"/builds/42", "text/html"},
		{"/offline.html", "text/html"},
		{"/sw.js", "text/javascript"},
		{"/manifest.webmanifest", "application/manifest+json"},
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			response := req(handler, method, test.path, "", "")
			if response.Code != http.StatusOK || !strings.HasPrefix(response.Header().Get("Content-Type"), test.contentType) || response.Header().Get("Cache-Control") != "no-cache" {
				t.Errorf("%s %s: status=%d headers=%v", method, test.path, response.Code, response.Header())
			}
		}
	}
	delete(files, "sw.js")
	if response := req(handler, http.MethodGet, "/sw.js", "", ""); response.Code != http.StatusNotFound {
		t.Fatalf("missing worker: %d %s", response.Code, response.Body.String())
	}
	if response := req(handler, http.MethodGet, "/api/unknown", "", ""); response.Code != http.StatusNotFound || strings.Contains(response.Body.String(), "SPA") {
		t.Fatal("unknown API route returned SPA")
	}
}
