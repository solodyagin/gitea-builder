package updates

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func updateFixture(t *testing.T) (*Service, storage.Build, storage.UpdatePublication, string) {
	t.Helper()
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	build := storage.Build{ProjectID: project.ID, Status: "running", Ref: "main", Priority: "normal"}
	if err := db.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&storage.Step{BuildID: build.ID, Name: "collect", Status: "success"}).Error; err != nil {
		t.Fatal(err)
	}
	cfg := new(config.Config)
	cfg.SecretKey = make([]byte, 32)
	cfg.Builder.ArtifactsDir = t.TempDir()
	keyID, pub, private, err := GenerateKey(cfg.SecretKey, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	settings := storage.UpdatePublication{ProjectID: project.ID, Enabled: true, BaseURL: "https://updates.example", LinuxBinary: "linux/application", LinuxMetadata: "linux/release.json", WindowsBinary: "windows/application.exe", WindowsMetadata: "windows/release.json", Revision: 1, KeyID: keyID, PublicKey: pub, PrivateKey: private}
	if err := db.Create(&settings).Error; err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(cfg.Builder.ArtifactsDir, fmt.Sprint(build.ID))
	for _, target := range []struct{ os, binary, metadata string }{{"linux", settings.LinuxBinary, settings.LinuxMetadata}, {"windows", settings.WindowsBinary, settings.WindowsMetadata}} {
		if err := os.MkdirAll(filepath.Join(directory, target.os), 0o700); err != nil {
			t.Fatal(err)
		}
		m := Manifest{Version: "1.2.3", OS: target.os, Arch: "amd64", Schema: 5, SourceSchemaMin: 4, SourceSchemaMax: 5, CompatibleFrom: []string{strings.Repeat("a", 64)}, URL: "https://ignored.example", ID: "ignored", SHA256: "ignored"}
		data, _ := json.Marshal(m)
		for name, data := range map[string][]byte{target.binary: []byte(target.os + " binary"), target.metadata: data} {
			if err := os.WriteFile(filepath.Join(directory, name), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return &Service{DB: db, Config: cfg}, build, settings, directory
}

func TestPrepareSignedBundles(t *testing.T) {
	service, build, settings, directory := updateFixture(t)
	snapshot, err := service.Snapshot(context.Background(), build)
	if err != nil || snapshot == nil || snapshot.PrivateKey != "" {
		t.Fatal("snapshot leaks secret", err)
	}
	bundles, err := service.Prepare(context.Background(), build, settings)
	if err != nil || len(bundles) != 2 {
		t.Fatal(err)
	}
	block, _ := pem.Decode([]byte(settings.PublicKey))
	public, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	for _, bundle := range bundles {
		var m Manifest
		if err := json.Unmarshal(bundle.Manifest, &m); err != nil {
			t.Fatal(err)
		}
		binary, err := os.ReadFile(filepath.Join(directory, bundle.BinaryPath))
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(binary)
		if !ed25519.Verify(public.(ed25519.PublicKey), bundle.Manifest, bundle.Signature) || m.ID != hex.EncodeToString(digest[:]) || m.ID != m.SHA256 || m.URL != BinaryURL(settings, bundle.Platform, m.ID) {
			t.Fatal("invalid signed bundle")
		}
	}
	// До атомарной активации в БД нет частично опубликованного комплекта.
	var count int64
	service.DB.Model(&storage.UpdateBundle{}).Count(&count)
	if count != 0 {
		t.Fatal("prepare persisted bundles")
	}
	if err := service.DB.Transaction(func(tx *gorm.DB) error { return Activate(tx, build, settings, bundles) }); err != nil {
		t.Fatal(err)
	}
	var current storage.UpdatePublication
	service.DB.First(&current, settings.ProjectID)
	if current.ActiveBuildID == nil || *current.ActiveBuildID != build.ID {
		t.Fatal("not activated")
	}
}

func TestPrepareRejectsUnsafeOrInvalidArtifacts(t *testing.T) {
	for _, name := range []string{"missing_windows", "symlink", "directory_link", "empty", "oversized", "metadata", "platform", "schema", "compatibility", "missing_field", "key_binding", "cancelled", "changed_settings", "uncollected"} {
		t.Run(name, func(t *testing.T) {
			service, build, settings, directory := updateFixture(t)
			windows := filepath.Join(directory, settings.WindowsBinary)
			metadata := filepath.Join(directory, settings.WindowsMetadata)
			ctx := context.Background()
			switch name {
			case "missing_windows":
				os.Remove(windows)
			case "symlink":
				os.Remove(windows)
				os.Symlink("../linux/application", windows)
			case "directory_link":
				os.Rename(filepath.Join(directory, "windows"), filepath.Join(directory, "other"))
				os.Symlink("other", filepath.Join(directory, "windows"))
			case "empty":
				os.WriteFile(windows, nil, 0o600)
			case "oversized":
				file, err := os.OpenFile(windows, os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				file.Truncate((128 << 20) + 1)
				file.Close()
			case "metadata":
				os.WriteFile(metadata, []byte("broken"), 0o600)
			case "platform", "schema", "compatibility", "missing_field":
				data, _ := os.ReadFile(metadata)
				var fields map[string]any
				json.Unmarshal(data, &fields)
				switch name {
				case "platform":
					fields["os"] = "linux"
				case "schema":
					fields["schema"] = 1
				case "compatibility":
					fields["compatible_from"] = []string{"invalid"}
				case "missing_field":
					delete(fields, "schema")
				}
				data, _ = json.Marshal(fields)
				os.WriteFile(metadata, data, 0o600)
			case "key_binding":
				encrypted, _ := storage.Encrypt(service.Config.SecretKey, "other project")
				service.DB.Model(&settings).Update("private_key", encrypted)
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "changed_settings":
				service.DB.Model(&settings).Update("revision", 2)
				settings.Revision = 1
			case "uncollected":
				service.DB.Model(&storage.Step{}).Where("build_id = ?", build.ID).Update("status", "failed")
			}
			if _, err := service.Prepare(ctx, build, settings); err == nil {
				t.Fatal("invalid update accepted")
			}
			var count int64
			service.DB.Model(&storage.UpdateBundle{}).Count(&count)
			if count != 0 {
				t.Fatal("partial publication")
			}
		})
	}
}

func TestActivationRejectsChangedConfiguration(t *testing.T) {
	service, build, settings, _ := updateFixture(t)
	bundles, err := service.Prepare(context.Background(), build, settings)
	if err != nil {
		t.Fatal(err)
	}
	service.DB.Model(&settings).Update("revision", 2)
	settings.Revision = 1
	if err := service.DB.Transaction(func(tx *gorm.DB) error { return Activate(tx, build, settings, bundles) }); err == nil {
		t.Fatal("stale configuration activated")
	}
	var count int64
	service.DB.Model(&storage.UpdateBundle{}).Count(&count)
	if count != 0 {
		t.Fatal("partial activation")
	}
}

func TestPublicPrefixValidation(t *testing.T) {
	for _, raw := range []string{"http://example.com", "https://user:secret@example.com", "https://example.com?token=secret", "https://example.com#fragment", "/relative", "https://example.com?"} {
		if ValidBase(raw) {
			t.Fatal("unsafe prefix", raw)
		}
	}
	if !ValidBase("https://updates.example/prefix") {
		t.Fatal("valid prefix rejected")
	}
}
