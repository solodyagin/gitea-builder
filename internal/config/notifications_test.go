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
	t.Setenv("ACLI_TEST_NOTIFICATION_SECRET", secret)
	t.Setenv("ACLI_TEST_NOTIFICATION_SECRET_FILE", "")
	valid := Notifications{Enabled: true, BuilderURL: "https://builder.example", Channels: []NotificationChannel{{Name: "operations", URL: "https://receiver.example/hook", SecretEnv: "ACLI_TEST_NOTIFICATION_SECRET"}}}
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
	if strings.Contains(string(encoded), secret) || strings.Contains(string(encoded), "receiver.example") || strings.Contains(string(encoded), "ACLI_TEST_NOTIFICATION_SECRET") {
		t.Fatal("channel secrets/address serialized")
	}
	for _, endpoint := range []string{"file:///tmp/file", "https://user:secret@receiver.example/hook", "https://receiver.example/hook?token=secret", "https://receiver.example/hook?", "https://receiver.example/#fragment", "https://receiver.example/../hook", "https://receiver.example/%2e%2e/hook", "https://receiver.example/with space"} {
		settings := Notifications{Enabled: true, BuilderURL: valid.BuilderURL, Channels: []NotificationChannel{{Name: "operations", URL: endpoint, SecretEnv: "ACLI_TEST_NOTIFICATION_SECRET"}}}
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
	t.Setenv("ACLI_TEST_NOTIFICATION_SECRET", "")
	secretFile := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secretFile, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ACLI_TEST_NOTIFICATION_SECRET_FILE", secretFile)
	if err := valid.LoadSecrets(); err != nil || valid.Channels[0].Secret != secret {
		t.Fatal("file secret not loaded", err)
	}
	t.Setenv("ACLI_TEST_NOTIFICATION_SECRET_FILE", "/missing-file")
	if valid.LoadSecrets() == nil {
		t.Fatal("missing file accepted")
	}
	t.Setenv("ACLI_TEST_NOTIFICATION_SECRET", "short")
	if valid.LoadSecrets() == nil {
		t.Fatal("short secret accepted")
	}
	disabled := Notifications{}
	if err := disabled.LoadSecrets(); err != nil {
		t.Fatal(err)
	}
}

func TestEmailNotificationConfiguration(t *testing.T) {
	t.Setenv("ACLI_TEST_SMTP_PASSWORD", "private-smtp-password")
	valid := func() Notifications {
		return Notifications{Enabled: true, BuilderURL: "https://builder.example", SMTP: NotificationSMTP{Address: "smtp.example.com:587", From: "builder@example.com", Username: "builder", PasswordEnv: "ACLI_TEST_SMTP_PASSWORD"}, Channels: []NotificationChannel{{Name: "mail", Type: "email", To: []string{"recipient@example.com"}}}}
	}
	settings := valid()
	if err := settings.LoadSecrets(); err != nil || settings.SMTP.TLS != "starttls" || settings.SMTP.Password != "private-smtp-password" {
		t.Fatal("SMTP settings not loaded", err)
	}
	encoded, _ := json.Marshal(settings)
	for _, private := range []string{"smtp.example.com", "recipient@example.com", "private-smtp-password", "ACLI_TEST_SMTP_PASSWORD"} {
		if strings.Contains(string(encoded), private) {
			t.Fatal("SMTP config serialized")
		}
	}
	cases := map[string]func(*Notifications){
		"recipient injection": func(settings *Notifications) {
			settings.Channels[0].To[0] = "recipient@example.com\r\nBcc: stolen@example.com"
		},
		"display name":       func(settings *Notifications) { settings.Channels[0].To[0] = "Name <recipient@example.com>" },
		"missing recipients": func(settings *Notifications) { settings.Channels[0].To = nil },
		"mixed transport":    func(settings *Notifications) { settings.Channels[0].URL = "https://receiver.example" },
		"unknown type":       func(settings *Notifications) { settings.Channels[0].Type = "telegram" },
		"sender injection":   func(settings *Notifications) { settings.SMTP.From += "\nBcc: stolen@example.com" },
		"no port":            func(settings *Notifications) { settings.SMTP.Address = "smtp.example.com" },
		"invalid port":       func(settings *Notifications) { settings.SMTP.Address = "smtp.example.com:99999" },
		"bad TLS":            func(settings *Notifications) { settings.SMTP.TLS = "insecure" },
		"plaintext AUTH":     func(settings *Notifications) { settings.SMTP.TLS = "none" },
		"missing password":   func(settings *Notifications) { settings.SMTP.PasswordEnv = "ACLI_MISSING_SMTP_PASSWORD" },
	}
	t.Setenv("ACLI_MISSING_SMTP_PASSWORD", "")
	t.Setenv("ACLI_MISSING_SMTP_PASSWORD_FILE", "")
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			settings := valid()
			mutate(&settings)
			if settings.LoadSecrets() == nil {
				t.Fatal("invalid SMTP config accepted")
			}
		})
	}
	passwordFile := filepath.Join(t.TempDir(), "smtp-password")
	if err := os.WriteFile(passwordFile, []byte("file-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ACLI_TEST_SMTP_PASSWORD", "")
	t.Setenv("ACLI_TEST_SMTP_PASSWORD_FILE", passwordFile)
	settings = valid()
	if err := settings.LoadSecrets(); err != nil || settings.SMTP.Password != "file-password" {
		t.Fatal("SMTP file password not loaded", err)
	}
	settings = valid()
	settings.SMTP.Username, settings.SMTP.PasswordEnv, settings.SMTP.TLS = "", "", "none"
	if err := settings.LoadSecrets(); err != nil {
		t.Fatal("trusted relay rejected", err)
	}
}
