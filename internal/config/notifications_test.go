package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNotificationChannelsAndSecrets(t *testing.T) {
	secret := strings.Repeat("signing-secret-", 3)
	t.Setenv("GB_TEST_NOTIFICATION_SECRET", secret)
	t.Setenv("GB_TEST_NOTIFICATION_SECRET_FILE", "")
	valid := Notifications{Enabled: true, BuilderURL: "https://builder.example", Channels: []NotificationChannel{{Name: "operations", URL: "https://receiver.example/hook", SecretEnv: "GB_TEST_NOTIFICATION_SECRET"}}}
	if err := valid.LoadSecrets(); err != nil || valid.Channels[0].Secret != secret {
		t.Fatal("secret not loaded", err)
	}
	if _, allowed := valid.Channel("operations", true); allowed {
		t.Fatal("channel allowed for personal project by default")
	}
	if _, allowed := valid.Channel("operations", false); !allowed {
		t.Fatal("shared channel unavailable")
	}
	encoded, _ := json.Marshal(valid)
	if strings.Contains(string(encoded), secret) || strings.Contains(string(encoded), "receiver.example") || strings.Contains(string(encoded), "GB_TEST_NOTIFICATION_SECRET") {
		t.Fatal("channel secrets/address serialized")
	}
	for _, endpoint := range []string{"file:///tmp/file", "https://user:secret@receiver.example/hook", "https://receiver.example/hook?token=secret", "https://receiver.example/hook?", "https://receiver.example/#fragment", "https://receiver.example/../hook", "https://receiver.example/%2e%2e/hook", "https://receiver.example/with space"} {
		settings := Notifications{Enabled: true, BuilderURL: valid.BuilderURL, Channels: []NotificationChannel{{Name: "operations", URL: endpoint, SecretEnv: "GB_TEST_NOTIFICATION_SECRET"}}}
		if settings.LoadSecrets() == nil {
			t.Fatalf("unsafe endpoint accepted: %s", endpoint)
		}
	}
	duplicate := valid
	duplicate.Channels = append([]NotificationChannel{}, valid.Channels[0], valid.Channels[0])
	if duplicate.LoadSecrets() == nil {
		t.Fatal("duplicate channels accepted")
	}
	missing := Notifications{Enabled: true, BuilderURL: valid.BuilderURL}
	if missing.LoadSecrets() == nil {
		t.Fatal("no channels accepted")
	}
	t.Setenv("GB_TEST_NOTIFICATION_SECRET", "")
	secretFile := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secretFile, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GB_TEST_NOTIFICATION_SECRET_FILE", secretFile)
	if err := valid.LoadSecrets(); err != nil || valid.Channels[0].Secret != secret {
		t.Fatal("file secret not loaded", err)
	}
	t.Setenv("GB_TEST_NOTIFICATION_SECRET_FILE", "/missing-file")
	if valid.LoadSecrets() == nil {
		t.Fatal("missing file accepted")
	}
	t.Setenv("GB_TEST_NOTIFICATION_SECRET", "short")
	if valid.LoadSecrets() == nil {
		t.Fatal("short secret accepted")
	}
	disabled := Notifications{}
	if err := disabled.LoadSecrets(); err != nil {
		t.Fatal(err)
	}
}
