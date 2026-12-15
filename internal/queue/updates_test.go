package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
	"gitea-builder/internal/updates"
)

func TestAtomicUpdateCompletion(t *testing.T) {
	for _, scenario := range []string{"success", "missing_windows", "runner_failure", "cancelled", "settings_changed", "key_changed", "shutdown", "panic"} {
		t.Run(scenario, func(t *testing.T) {
			db := testutil.DB(t)
			project := testutil.Project(t, db)
			cfg := new(config.Config)
			cfg.SecretKey = make([]byte, 32)
			cfg.Builder.ArtifactsDir = t.TempDir()
			id, pub, key, err := updates.GenerateKey(cfg.SecretKey, project.ID)
			if err != nil {
				t.Fatal(err)
			}
			settings := storage.UpdatePublication{ProjectID: project.ID, Enabled: true, BaseURL: "https://updates.example", LinuxBinary: "application", LinuxMetadata: "linux.json", WindowsBinary: "application.exe", WindowsMetadata: "windows.json", Revision: 1, KeyID: id, PublicKey: pub, PrivateKey: key}
			if err := db.Create(&settings).Error; err != nil {
				t.Fatal(err)
			}
			q := New(db, nil, 1, time.Minute, "skip")
			q.Updates = &updates.Service{DB: db, Config: cfg}
			currentScenario := "success"
			q.Runner = runFunc(func(ctx context.Context, b storage.Build) error {
				directory := filepath.Join(cfg.Builder.ArtifactsDir, fmt.Sprint(b.ID))
				if err := os.MkdirAll(directory, 0o700); err != nil {
					return err
				}
				for _, target := range []struct{ os, binary, metadata string }{{"linux", settings.LinuxBinary, settings.LinuxMetadata}, {"windows", settings.WindowsBinary, settings.WindowsMetadata}} {
					if currentScenario == "missing_windows" && target.os == "windows" {
						continue
					}
					m := updates.Manifest{Version: "1", OS: target.os, Arch: "amd64", Schema: 1, SourceSchemaMin: 1, SourceSchemaMax: 1, CompatibleFrom: []string{}}
					data, _ := json.Marshal(m)
					for name, data := range map[string][]byte{target.binary: []byte(target.os), target.metadata: data} {
						if err := os.WriteFile(filepath.Join(directory, name), data, 0o600); err != nil {
							return err
						}
					}
				}
				if err := db.Create(&storage.Step{BuildID: b.ID, Name: "collect", Status: "success"}).Error; err != nil {
					return err
				}
				switch currentScenario {
				case "runner_failure":
					return errors.New("build failed")
				case "cancelled":
					return q.Cancel(b.ID, "test cancellation")
				case "settings_changed":
					return db.Model(&settings).Update("revision", 2).Error
				case "key_changed":
					return db.Model(&settings).Update("key_id", "different").Error
				case "shutdown":
					return db.Model(&b).Update("cancel_reason", "shutdown").Error
				case "panic":
					panic("test panic")
				}
				return nil
			})
			execute := func() storage.Build {
				t.Helper()
				b := storage.Build{ProjectID: project.ID, Status: "running", Ref: "main", Priority: "normal"}
				if err := db.Create(&b).Error; err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(context.Background())
				q.active[b.ID] = cancel
				q.wg.Add(1)
				q.run(ctx, cancel, b)
				if err := db.First(&b, b.ID).Error; err != nil {
					t.Fatal(err)
				}
				return b
			}
			previous := execute()
			if previous.Status != "success" {
				t.Fatal("initial publication", previous.CancelReason)
			}
			currentScenario = scenario
			next := execute()
			var current storage.UpdatePublication
			db.First(&current, project.ID)
			var count int64
			db.Model(&storage.UpdateBundle{}).Where("build_id = ?", next.ID).Count(&count)
			if scenario == "success" {
				if next.Status != "success" || count != 2 || current.ActiveBuildID == nil || *current.ActiveBuildID != next.ID {
					t.Fatal("successful completion not atomic", next.Status, count)
				}
			} else {
				expected := "failed"
				if scenario == "cancelled" {
					expected = "cancelled"
				}
				if next.Status != expected || count != 0 || current.ActiveBuildID == nil || *current.ActiveBuildID != previous.ID {
					t.Fatal("previous publication lost", next.Status, count)
				}
			}
		})
	}
}
