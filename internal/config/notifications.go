package config

import (
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var (
	notificationChannelName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	notificationSecretEnv   = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
)

type NotificationChannel struct {
	Name                  string   `yaml:"name" json:"name"`
	Type                  string   `yaml:"type" json:"-"`
	To                    []string `yaml:"to" json:"-"`
	URL                   string   `yaml:"url" json:"-"`
	SecretEnv             string   `yaml:"secret_env" json:"-"`
	Secret                string   `yaml:"-" json:"-"`
	AllowPersonalProjects bool     `yaml:"allow_personal_projects" json:"-"`
}

type NotificationSMTP struct {
	Address     string `yaml:"address" json:"-"`
	TLS         string `yaml:"tls" json:"-"`
	From        string `yaml:"from" json:"-"`
	Username    string `yaml:"username" json:"-"`
	PasswordEnv string `yaml:"password_env" json:"-"`
	Password    string `yaml:"-" json:"-"`
}

type Notifications struct {
	SMTP       NotificationSMTP      `yaml:"smtp" json:"-"`
	Enabled    bool                  `yaml:"enabled"`
	BuilderURL string                `yaml:"builder_url"`
	Channels   []NotificationChannel `yaml:"channels"`
}

// LoadSecrets проверяет каналы администратора и загружает ключи HMAC и SMTP-пароль только из окружения или secret-файлов.
func (settings *Notifications) LoadSecrets() error {
	for _, channel := range settings.Channels {
		if channel.Type == "email" || len(channel.To) != 0 {
			return fmt.Errorf("legacy email notification channels are unsupported: remove type: email and to, configure notifications.smtp and personal subscriptions")
		}
	}
	if !settings.Enabled {
		return nil
	}
	if !notificationURL(settings.BuilderURL) || len(settings.Channels) > 20 || (len(settings.Channels) == 0 && settings.SMTP.Address == "") {
		return fmt.Errorf("notifications requires builder_url and SMTP or 1..20 webhook channels")
	}
	if settings.SMTP.Address != "" {
		if err := settings.SMTP.load(); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for index := range settings.Channels {
		channel := &settings.Channels[index]
		if !notificationChannelName.MatchString(channel.Name) || seen[channel.Name] {
			return fmt.Errorf("invalid or duplicate notification channel configuration")
		}
		seen[channel.Name] = true
		switch channel.Type {
		case "", "webhook":
			if !notificationURL(channel.URL) || !notificationSecretEnv.MatchString(channel.SecretEnv) || len(channel.To) != 0 {
				return fmt.Errorf("invalid webhook notification channel configuration")
			}
		default:
			return fmt.Errorf("invalid notification channel type")
		}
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
			if (channel.Type == "" || channel.Type == "webhook") && channel.Name == name && (!personal || channel.AllowPersonalProjects) {
				return channel, true
			}
		}
	}
	return NotificationChannel{}, false
}

// notificationMailbox допускает один ASCII-адрес без отображаемого имени и управляющих символов.
func notificationMailbox(value string) bool {
	for _, character := range value {
		if character <= 32 || character >= 127 {
			return false
		}
	}
	address, err := mail.ParseAddress(value)
	return err == nil && address.Name == "" && address.Address == value
}

// load проверяет SMTP и читает пароль только из окружения или secret-файла; AUTH требует TLS.
func (settings *NotificationSMTP) load() error {
	host, port, err := net.SplitHostPort(settings.Address)
	number, portErr := strconv.Atoi(port)
	if err != nil || host == "" || strings.ContainsAny(host, " /\\\r\n\t") || portErr != nil || number < 1 || number > 65535 || !notificationMailbox(settings.From) {
		return fmt.Errorf("invalid notification SMTP address or sender")
	}
	if settings.TLS == "" {
		settings.TLS = "starttls"
	}
	if settings.TLS != "starttls" && settings.TLS != "tls" && settings.TLS != "none" {
		return fmt.Errorf("invalid notification SMTP TLS mode")
	}
	settings.Password = ""
	if settings.Username == "" {
		if settings.PasswordEnv != "" {
			return fmt.Errorf("notification SMTP password requires username")
		}
		return nil
	}
	if settings.TLS == "none" || !notificationSecretEnv.MatchString(settings.PasswordEnv) {
		return fmt.Errorf("notification SMTP authentication requires TLS and password_env")
	}
	settings.Password = os.Getenv(settings.PasswordEnv)
	if settings.Password == "" && os.Getenv(settings.PasswordEnv+"_FILE") != "" {
		password, err := os.ReadFile(os.Getenv(settings.PasswordEnv + "_FILE"))
		if err != nil {
			return fmt.Errorf("cannot read notification SMTP password file")
		}
		settings.Password = strings.TrimSpace(string(password))
	}
	if settings.Password == "" {
		return fmt.Errorf("notification SMTP password is empty")
	}
	return nil
}

// EmailEnabled показывает доступность персональной почты независимо от webhook-каналов.
func (settings Notifications) EmailEnabled() bool {
	return settings.Enabled && settings.SMTP.Address != ""
}
