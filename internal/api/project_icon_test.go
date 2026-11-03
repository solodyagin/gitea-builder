package api

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"time"

	"gitea-builder/internal/storage"
)

func iconFixture(t *testing.T, width, height int, format string) string {
	t.Helper()
	picture := image.NewNRGBA(image.Rect(0, 0, width, height))
	for row := range height {
		for column := range width {
			picture.SetNRGBA(column, row, color.NRGBA{R: 200, G: 100, B: 50, A: 128})
		}
	}
	var output bytes.Buffer
	var err error
	if format == "jpeg" {
		err = jpeg.Encode(&output, picture, nil)
	} else {
		err = png.Encode(&output, picture)
	}
	if err != nil {
		t.Fatal(err)
	}
	return "data:image/" + format + ";base64," + base64.StdEncoding.EncodeToString(output.Bytes())
}

func TestNormalizeProjectIcon(t *testing.T) {
	for _, scenario := range []struct {
		name, format                         string
		width, height, wantWidth, wantHeight int
	}{
		{"wide", "png", 256, 128, 128, 64},
		{"tall", "jpeg", 32, 256, 16, 128},
		{"small", "png", 16, 8, 16, 8},
		{"narrow", "png", 1, 2048, 1, 128},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			result, err := normalizeProjectIcon(iconFixture(t, scenario.width, scenario.height, scenario.format))
			if err != nil {
				t.Fatal(err)
			}
			data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(result, "data:image/png;base64,"))
			if err != nil {
				t.Fatal(err)
			}
			picture, err := png.Decode(bytes.NewReader(data))
			if err != nil || picture.Bounds().Dx() != scenario.wantWidth || picture.Bounds().Dy() != scenario.wantHeight {
				t.Fatalf("unexpected dimensions: %v, %v", picture, err)
			}
			if scenario.format == "png" {
				_, _, _, alpha := picture.At(0, 0).RGBA()
				if alpha != 128*257 {
					t.Fatalf("transparency lost: %d", alpha)
				}
			}
			if repeated, err := normalizeProjectIcon(result); err != nil || repeated != result {
				t.Fatal("normalization is not stable", err)
			}
		})
	}
	valid := iconFixture(t, 1, 1, "png")
	for _, invalid := range []string{
		"https://example.org/icon.png", "data:image/svg+xml;base64,PHN2Zy8+", "data:image/webp;base64,AAAA",
		"data:image/png;base64,broken", strings.Replace(valid, "image/png", "image/jpeg", 1),
		"data:image/png;base64," + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0}, projectIconMaxBytes+1)),
		iconFixture(t, 2049, 1, "png"), valid[:len(valid)/2],
	} {
		if _, err := normalizeProjectIcon(invalid); err == nil {
			t.Fatal("invalid icon accepted")
		}
	}
	if result, err := normalizeProjectIcon(""); result != "" || err != nil {
		t.Fatal("empty icon rejected")
	}
}

func TestProjectIconRemovesMetadata(t *testing.T) {
	encoded := iconFixture(t, 16, 8, "png")
	original, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	metadata := []byte("Comment\x00private-image-metadata")
	var chunk bytes.Buffer
	if err := binary.Write(&chunk, binary.BigEndian, uint32(len(metadata))); err != nil {
		t.Fatal(err)
	}
	chunk.WriteString("tEXt")
	chunk.Write(metadata)
	if err := binary.Write(&chunk, binary.BigEndian, crc32.ChecksumIEEE(chunk.Bytes()[4:])); err != nil {
		t.Fatal(err)
	}
	withMetadata := append(append(append([]byte{}, original[:33]...), chunk.Bytes()...), original[33:]...)
	normalized, err := normalizeProjectIcon("data:image/png;base64," + base64.StdEncoding.EncodeToString(withMetadata))
	if err != nil {
		t.Fatal(err)
	}
	result, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(normalized, "data:image/png;base64,"))
	if err != nil || bytes.Contains(result, metadata) || bytes.Contains(result, []byte("tEXt")) {
		t.Fatal("source metadata retained", err)
	}
}

func TestProjectIconLifecycleAndPermissions(t *testing.T) {
	serverAPI, handler, project, admin := fixture(t)
	owner, ownerToken := permissionUser(t, serverAPI, storage.User{Username: "icon-owner", Role: "developer"})
	_, other := permissionUser(t, serverAPI, storage.User{Username: "icon-other", Role: "developer"})
	_, viewer := permissionUser(t, serverAPI, storage.User{Username: "icon-viewer", Role: "viewer"})
	project.OwnerID = &owner.ID
	if err := serverAPI.DB.Save(&project).Error; err != nil {
		t.Fatal(err)
	}
	build := storage.Build{ProjectID: project.ID, Status: "success", QueuedAt: time.Now()}
	if err := serverAPI.DB.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/projects/%d", project.ID)
	firstIcon := iconFixture(t, 256, 128, "png")
	body, _ := json.Marshal(map[string]any{"icon": firstIcon})
	for _, token := range []string{other, viewer} {
		if response := req(handler, "PATCH", path, token, string(body)); response.Code != 403 {
			t.Fatalf("unauthorized icon change: %d", response.Code)
		}
	}
	response := req(handler, "PATCH", path, ownerToken, string(body))
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var saved storage.Project
	if err := json.Unmarshal(response.Body.Bytes(), &saved); err != nil || saved.Icon == "" || saved.Icon == firstIcon {
		t.Fatal("icon not normalized", err)
	}
	firstIcon = saved.Icon
	for _, invalid := range []string{`{"icon":null}`, `{"icon":42}`, `{"icon":"invalid","name":"changed"}`, `{"icon":"","name":""}`} {
		if response := req(handler, "PATCH", path, ownerToken, invalid); response.Code != 400 {
			t.Fatalf("invalid update accepted: %d", response.Code)
		}
		if err := serverAPI.DB.First(&saved, project.ID).Error; err != nil || saved.Icon != firstIcon || saved.Name != project.Name {
			t.Fatal("failed update changed project", err)
		}
	}
	if response := req(handler, "PATCH", path, ownerToken, `{"name":"renamed"}`); response.Code != 200 {
		t.Fatal(response.Code)
	}
	if err := serverAPI.DB.First(&saved, project.ID).Error; err != nil || saved.Icon != firstIcon {
		t.Fatal("omitted icon changed", err)
	}
	body, _ = json.Marshal(map[string]any{"icon": iconFixture(t, 8, 16, "jpeg")})
	if response := req(handler, "PATCH", path, admin, string(body)); response.Code != 200 {
		t.Fatal(response.Code)
	}
	if err := serverAPI.DB.First(&saved, project.ID).Error; err != nil || saved.Icon == firstIcon {
		t.Fatal("admin replacement failed", err)
	}
	for _, endpoint := range []string{"/api/projects", "/api/builds", fmt.Sprintf("/api/builds/%d", build.ID)} {
		response := req(handler, "GET", endpoint, ownerToken, "")
		if response.Code != 200 || !strings.Contains(response.Body.String(), saved.Icon) {
			t.Fatal("current icon missing", endpoint, response.Code)
		}
	}
	if response := req(handler, "PATCH", path, ownerToken, `{"icon":""}`); response.Code != 200 {
		t.Fatal(response.Code)
	}
	if err := serverAPI.DB.First(&saved, project.ID).Error; err != nil || saved.Icon != "" {
		t.Fatal("icon not removed", err)
	}
	body, _ = json.Marshal(map[string]any{"name": "created-with-icon", "repo_url": "https://example.org/repo", "webhook_secret": "1234567890123456", "icon": firstIcon})
	response = req(handler, "POST", "/api/projects", ownerToken, string(body))
	if response.Code != 200 || !strings.Contains(response.Body.String(), firstIcon) {
		t.Fatal("create with icon failed", response.Code)
	}
	var events []storage.AuditEvent
	if err := serverAPI.DB.Where("action = ?", "project.update").Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range events {
		encoded, _ := json.Marshal(event)
		if strings.Contains(string(encoded), "data:image") || strings.Contains(string(encoded), "base64") {
			t.Fatal("image leaked to audit")
		}
		if strings.Join(event.Fields, ",") == "icon" && event.Outcome == "success" {
			found = true
		}
	}
	if !found {
		t.Fatal("icon field missing from audit")
	}
}
