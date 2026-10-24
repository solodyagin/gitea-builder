package config

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
)

var (
	notificationChannelName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	notificationSecretEnv   = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
)

type NotificationChannel struct {
	Name                  string `yaml:"name" json:"name"`
	URL                   string `yaml:"url" json:"-"`
	SecretEnv             string `yaml:"secret_env" json:"-"`
	Secret                string `yaml:"-" json:"-"`
	AllowPersonalProjects bool   `yaml:"allow_personal_projects" json:"-"`
}

type Notifications struct {
	Enabled    bool                  `yaml:"enabled"`
	BuilderURL string                `yaml:"builder_url"`
	Channels   []NotificationChannel `yaml:"channels"`
}

// LoadSecrets проверяет каналы администратора и загружает ключи HMAC только из окружения или secret-файлов.
func (settings *Notifications) LoadSecrets() error {
	if !settings.Enabled {
		return nil
	}
	if !notificationURL(settings.BuilderURL) || len(settings.Channels) == 0 || len(settings.Channels) > 20 {
		return fmt.Errorf("notifications requires builder_url and 1..20 channels")
	}
	seen := map[string]bool{}
	for index := range settings.Channels {
		channel := &settings.Channels[index]
		if !notificationChannelName.MatchString(channel.Name) || seen[channel.Name] || !notificationURL(channel.URL) || !notificationSecretEnv.MatchString(channel.SecretEnv) {
			return fmt.Errorf("invalid or duplicate notification channel configuration")
		}
		seen[channel.Name] = true
		channel.Secret = os.Getenv(channel.SecretEnv)
		if channel.Secret == "" && os.Getenv(channel.SecretEnv+"_FILE") != "" {
			secret, err := os.ReadFile(os.Getenv(channel.SecretEnv + "_FILE"))
			if err != nil {
				return fmt.Errorf("cannot read notification channel secret file")
			}
			channel.Secret = strings.TrimSpace(string(secret))
		}
		if len(channel.Secret) < 32 {
			return fmt.Errorf("notification channel secret must contain at least 32 bytes")
		}
	}
	return nil
}

// notificationURL разрешает только явный HTTP(S) адрес без credentials и параметров, которые могли бы раскрыть секрет.
func notificationURL(value string) bool {
	endpoint, err := url.Parse(value)
	if err != nil || endpoint.Hostname() == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" || endpoint.RawPath != "" || strings.ContainsAny(value, "\\\r\n\t ") {
		return false
	}
	for _, segment := range strings.Split(endpoint.Path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// Channel возвращает только включённый канал, разрешённый для общего или личного проекта.
func (settings Notifications) Channel(name string, personal bool) (NotificationChannel, bool) {
	if settings.Enabled {
		for _, channel := range settings.Channels {
			if channel.Name == name && (!personal || channel.AllowPersonalProjects) {
				return channel, true
			}
		}
	}
	return NotificationChannel{}, false
}
