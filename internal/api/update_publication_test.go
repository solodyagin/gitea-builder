package api

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"

	"gitea-builder/internal/storage"
	"gitea-builder/internal/updates"
)

func TestUpdatePublicationLifecycle(t *testing.T) {
	server, handler, build, admin, directory := artifactFixture(t)
	base := fmt.Sprintf("/api/projects/%d/update-publication", build.ProjectID)
	owner, ownerToken := permissionUser(t, server, storage.User{Username: "update-owner", Role: "developer"})
	server.DB.Model(&storage.Project{}).Where("id = ?", build.ProjectID).Update("owner_id", owner.ID)
	_, viewer := permissionUser(t, server, storage.User{Username: "update-viewer", Role: "viewer"})
	for _, endpoint := range []string{base, base + "/public-key"} {
		if response := req(handler, "GET", endpoint, viewer, ""); response.Code != 403 && response.Code != 404 {
			t.Fatal("viewer access", response.Code)
		}
	}
	if req(handler, "POST", base+"/key", ownerToken, `{"confirm":true}`).Code != 403 {
		t.Fatal("owner created key")
	}
	if req(handler, "POST", base+"/key", admin, `{}`).Code != 400 {
		t.Fatal("unconfirmed key creation")
	}
	if response := req(handler, "POST", base+"/key", admin, `{"confirm":true}`); response.Code != 204 {
		t.Fatal(response.Code, response.Body.String())
	}
	var stored storage.UpdatePublication
	server.DB.First(&stored, build.ProjectID)
	plaintext, err := storage.Decrypt(server.Config.SecretKey, stored.PrivateKey)
	if err != nil || !strings.HasPrefix(plaintext, fmt.Sprintf("%d:%s:", build.ProjectID, stored.KeyID)) {
		t.Fatal("key not encrypted and bound", err)
	}
	response := req(handler, "GET", base, ownerToken, "")
	if response.Code != 200 || strings.Contains(response.Body.String(), stored.PrivateKey) || strings.Contains(response.Body.String(), plaintext) || strings.Contains(response.Body.String(), "private_key") {
		t.Fatal("secret exposed", response.Code)
	}
	keyResponse := req(handler, "GET", base+"/public-key", ownerToken, "")
	block, _ := pem.Decode(keyResponse.Body.Bytes())
	if block == nil {
		t.Fatal("missing public key")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	tlsServer := httptest.NewTLSServer(handler)
	defer tlsServer.Close()
	input := updateSettingsInput{Enabled: true, BaseURL: tlsServer.URL, LinuxBinary: "linux/application", LinuxMetadata: "linux/release.json", WindowsBinary: "windows/application.exe", WindowsMetadata: "windows/release.json"}
	data, _ := json.Marshal(input)
	if response := req(handler, "PUT", base, ownerToken, string(data)); response.Code != 204 {
		t.Fatal(response.Code, response.Body.String())
	}
	publicPath := fmt.Sprintf("/api/projects/%d/updates/linux-amd64/latest.manifest.json", build.ProjectID)
	if req(handler, "GET", publicPath, "", "").Code != 404 {
		t.Fatal("unpublished available")
	}
	for _, platform := range []string{"linux", "windows"} {
		if err := os.MkdirAll(filepath.Join(directory, platform), 0o700); err != nil {
			t.Fatal(err)
		}
		binary := "application"
		if platform == "windows" {
			binary += ".exe"
		}
		if err := os.WriteFile(filepath.Join(directory, platform, binary), []byte(platform+" binary"), 0o600); err != nil {
			t.Fatal(err)
		}
		m := updates.Manifest{Version: "2.0", OS: platform, Arch: "amd64", Schema: 2, SourceSchemaMin: 1, SourceSchemaMax: 2, CompatibleFrom: []string{strings.Repeat("a", 64)}}
		bytes, _ := json.Marshal(m)
		if err := os.WriteFile(filepath.Join(directory, platform, "release.json"), bytes, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	settings, err := server.Queue.Updates.Snapshot(context.Background(), build)
	if err != nil || settings == nil {
		t.Fatal(err)
	}
	bundles, err := server.Queue.Updates.Prepare(context.Background(), build, *settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.DB.Transaction(func(tx *gorm.DB) error { return updates.Activate(tx, build, *settings, bundles) }); err != nil {
		t.Fatal(err)
	}
	for _, platform := range []string{"linux-amd64", "windows-amd64"} {
		url := updates.ChannelURL(*settings, platform)
		// Настоящий HTTPS-клиент получает три ресурса без токена.
		read := func(url string) []byte {
			t.Helper()
			response, err := tlsServer.Client().Get(url)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != 200 || response.Header.Get("Cache-Control") != "no-store" {
				t.Fatal(response.StatusCode)
			}
			data, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
		manifest := read(url)
		signature := read(url + ".ed25519")
		if !ed25519.Verify(key.(ed25519.PublicKey), manifest, signature) {
			t.Fatal("invalid signature")
		}
		var m updates.Manifest
		if err := json.Unmarshal(manifest, &m); err != nil {
			t.Fatal(err)
		}
		binary := read(m.URL)
		digest := sha256.Sum256(binary)
		if m.ID != m.SHA256 || m.SHA256 != hex.EncodeToString(digest[:]) {
			t.Fatal("invalid binary digest")
		}
		head, err := tlsServer.Client().Head(url)
		if err != nil {
			t.Fatal(err)
		}
		head.Body.Close()
		if head.StatusCode != 200 || head.ContentLength != int64(len(manifest)) {
			t.Fatal("HEAD", head.StatusCode)
		}
	}
	// Повторный PUT без изменений не должен сбрасывать опубликованный комплект.
	if req(handler, "PUT", base, ownerToken, string(data)).Code != 204 || req(handler, "GET", publicPath, "", "").Code != 200 {
		t.Fatal("idempotent save reset publication")
	}
	// Изменение файла не должно подменить содержимое неизменяемого адреса.
	if err := os.WriteFile(filepath.Join(directory, input.LinuxBinary), []byte("modified"), 0o600); err != nil {
		t.Fatal(err)
	}
	if req(handler, "GET", fmt.Sprintf("/api/projects/%d/updates/linux-amd64/binaries/%s", build.ProjectID, bundles[0].SHA256), "", "").Code != 409 {
		t.Fatal("modified binary served")
	}
	if req(handler, "POST", base+"/key", admin, `{"confirm":true}`).Code != 204 {
		t.Fatal("rotation failed")
	}
	if req(handler, "GET", publicPath, "", "").Code != 404 {
		t.Fatal("rotation did not close channel")
	}
	server.DB.First(&stored, build.ProjectID)
	if stored.Enabled || stored.ActiveBuildID != nil {
		t.Fatal("rotation did not disable publication")
	}
}

func TestUpdatePublicationValidation(t *testing.T) {
	_, handler, build, admin, _ := artifactFixture(t)
	base := fmt.Sprintf("/api/projects/%d/update-publication", build.ProjectID)
	for _, body := range []string{`{"enabled":true}`, `{"base_url":"http://example.com"}`, `{"linux_binary":"../secret"}`, `{"environment":"production"}`, `{"linux_binary":"same","windows_binary":"same"}`} {
		response := req(handler, "PUT", base, admin, body)
		if response.Code != 400 {
			t.Fatal("accepted invalid settings", response.Code)
		}
	}
	for _, path := range []string{"unknown/latest.manifest.json", "linux-amd64/binaries/not-a-digest"} {
		if req(handler, "GET", fmt.Sprintf("/api/projects/%d/updates/%s", build.ProjectID, path), "", "").Code != 404 {
			t.Fatal("invalid public path")
		}
	}
	if req(handler, "GET", base, "", "").Code != http.StatusUnauthorized {
		t.Fatal("anonymous management")
	}
}
