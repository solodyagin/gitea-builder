package config

import (
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Zitadel struct {
	Enabled     bool                   `yaml:"enabled"`
	Issuer      string                 `yaml:"issuer"`
	ClientID    string                 `yaml:"client_id"`
	RoleMapping map[string]ZitadelRole `yaml:"role_mapping"`
}

type Config struct {
	Notifications Notifications `yaml:"notifications"`
	Gitea         Gitea         `yaml:"gitea"`
	Retention     Retention     `yaml:"retention"`
	Zitadel       Zitadel       `yaml:"zitadel"`
	Server        struct {
		Host           string
		Port           int
		CORSOrigins    []string      `yaml:"cors_origins"`
		JWTSecret      string        `yaml:"jwt_secret"`
		AccessTTL      time.Duration `yaml:"access_token_ttl"`
		RefreshTTL     time.Duration `yaml:"refresh_token_ttl"`
		SecureCookie   bool          `yaml:"secure_cookie"`
		TrustedProxies []string      `yaml:"trusted_proxies"`
	}
	Database struct{ Driver, DSN string }
	Queue    struct {
		MaxConcurrent  int           `yaml:"max_concurrent"`
		DedupeStrategy string        `yaml:"dedupe_strategy"`
		TaskTimeout    time.Duration `yaml:"task_timeout"`
	}
	Builder struct {
		DockerHost    string `yaml:"docker_host"`
		Network       string `yaml:"network"`
		GoProxy       string `yaml:"go_proxy"`
		GoNoProxy     string `yaml:"go_no_proxy"`
		GoNoSumDB     string `yaml:"go_no_sum_db"`
		GitCAFile     string `yaml:"git_ca_file"`
		Image         string
		ContainerUser string `yaml:"container_user"`
		Workdir       string
		ArtifactsDir  string     `yaml:"artifacts_dir"`
		EnableCache   bool       `yaml:"enable_cache"` // Сохраняет кэш зависимостей отдельно для каждого проекта.
		Cache         BuildCache `yaml:"cache"`
	}
	Deployer struct {
		SSHKeyPath     string `yaml:"ssh_key_path"`
		KnownHostsPath string `yaml:"known_hosts_path"`
		StrictHostKey  bool   `yaml:"strict_host_key"`
		Rsync          bool
		Transport      string `yaml:"transport"`
	}
	Logging struct{ Level, Format, Dir string }
	Webhook struct {
		DedupeWindow time.Duration `yaml:"dedupe_window"`
	}
	SecretKey []byte `yaml:"-"`
}

// Load загружает YAML, применяет значения окружения и проверяет секреты и рабочие ограничения.
func Load(path string) (*Config, error) {
	configuration := new(Config)
	configuration.Retention = Retention{Interval: time.Hour, ArtifactDays: 30, LogDays: 30, KeepArtifacts: 20, MinFreeBytes: 1024 * 1024 * 1024}
	configuration.Server.Host = "0.0.0.0"
	configuration.Server.Port = 8080
	configuration.Server.AccessTTL = 15 * time.Minute
	configuration.Server.RefreshTTL = 7 * 24 * time.Hour
	configuration.Database.Driver = "sqlite"
	configuration.Database.DSN = "./data/builder.db"
	configuration.Queue.MaxConcurrent = 2
	configuration.Queue.TaskTimeout = 30 * time.Minute
	configuration.Queue.DedupeStrategy = "replace"
	configuration.Builder.Image = "gitea-builder:2026-10-30.1"
	configuration.Builder.DockerHost = "unix:///var/run/docker.sock"
	configuration.Builder.ContainerUser = "root"
	configuration.Builder.ArtifactsDir = "./data/artifacts"
	configuration.Builder.Workdir = "./data/builds"
	configuration.Builder.EnableCache = true
	configuration.Builder.Cache = BuildCache{MaxBytes: 10 * 1024 * 1024 * 1024, IdleTTL: 720 * time.Hour, CleanupInterval: time.Hour}
	configuration.Deployer.StrictHostKey = true
	configuration.Deployer.Transport = "scp"
	configuration.Logging.Dir = "./data/logs"
	configuration.Logging.Level = "info"
	configuration.Logging.Format = "json"
	configData, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err = yaml.Unmarshal(configData, configuration); err != nil {
		return nil, err
	}
	for _, name := range []string{"JWT_SECRET", "SECRET_KEY"} {
		if os.Getenv(name) == "" && os.Getenv(name+"_FILE") != "" {
			value, err := os.ReadFile(os.Getenv(name + "_FILE"))
			if err != nil {
				return nil, err
			}
			if err = os.Setenv(name, strings.TrimSpace(string(value))); err != nil {
				return nil, err
			}
		}
	}
	if environmentValue := os.Getenv("JWT_SECRET"); environmentValue != "" {
		configuration.Server.JWTSecret = environmentValue
	}
	if environmentValue := os.Getenv("DATABASE_DSN"); environmentValue != "" {
		configuration.Database.DSN = environmentValue
	}
	if environmentValue := os.Getenv("BUILDER_IMAGE"); environmentValue != "" {
		configuration.Builder.Image = environmentValue
	}
	if environmentValue := os.Getenv("BUILDER_NETWORK"); environmentValue != "" {
		configuration.Builder.Network = environmentValue
	}
	if environmentValue := os.Getenv("BUILDER_GIT_CA_FILE"); environmentValue != "" {
		configuration.Builder.GitCAFile = environmentValue
	}
	for name, destination := range map[string]*string{
		"BUILDER_GOPROXY":   &configuration.Builder.GoProxy,
		"BUILDER_GONOPROXY": &configuration.Builder.GoNoProxy,
		"BUILDER_GONOSUMDB": &configuration.Builder.GoNoSumDB,
	} {
		if value := os.Getenv(name); value != "" {
			*destination = value
		}
	}
	if err := configuration.Builder.Cache.Validate(); err != nil {
		return nil, err
	}
	if err := ValidateGoModuleSettings(configuration.Builder.GoProxy, configuration.Builder.GoNoProxy, configuration.Builder.GoNoSumDB); err != nil {
		return nil, err
	}
	if environmentValue := os.Getenv("DATABASE_DRIVER"); environmentValue != "" {
		configuration.Database.Driver = environmentValue
	}
	configuration.Gitea.Token = os.Getenv("GITEA_TOKEN")
	if configuration.Gitea.Enabled && configuration.Gitea.Token == "" && os.Getenv("GITEA_TOKEN_FILE") != "" {
		value, err := os.ReadFile(os.Getenv("GITEA_TOKEN_FILE"))
		if err != nil {
			return nil, fmt.Errorf("cannot read GITEA_TOKEN_FILE")
		}
		configuration.Gitea.Token = strings.TrimSpace(string(value))
	}
	if file := os.Getenv("DATABASE_PASSWORD_FILE"); file != "" {
		value, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		password := strings.TrimSpace(string(value))
		if strings.ContainsAny(password, "' \n\r\t") {
			return nil, fmt.Errorf("database password file must contain a token without whitespace or quotes")
		}
		configuration.Database.DSN += " password=" + password
	}
	configuration.SecretKey, err = hex.DecodeString(os.Getenv("SECRET_KEY"))
	if err != nil || len(configuration.SecretKey) != 32 {
		return nil, fmt.Errorf("SECRET_KEY must be 64 hex characters (32 bytes)")
	}
	if len(configuration.Server.JWTSecret) < 32 {
		return nil, fmt.Errorf("JWT_SECRET must contain at least 32 characters")
	}
	if configuration.Queue.MaxConcurrent < 1 || configuration.Queue.MaxConcurrent > 32 || configuration.Queue.TaskTimeout <= 0 {
		return nil, fmt.Errorf("invalid queue limits")
	}
	if configuration.Server.AccessTTL <= 0 || configuration.Server.RefreshTTL <= 0 {
		return nil, fmt.Errorf("invalid token TTL")
	}
	for _, proxy := range configuration.Server.TrustedProxies {
		if net.ParseIP(proxy) != nil {
			continue
		}
		if _, _, err := net.ParseCIDR(proxy); err != nil {
			return nil, fmt.Errorf("server.trusted_proxies must contain only IP addresses or CIDR networks")
		}
	}
	if configuration.Queue.DedupeStrategy != "replace" && configuration.Queue.DedupeStrategy != "skip" && configuration.Queue.DedupeStrategy != "parallel" {
		return nil, fmt.Errorf("invalid dedupe strategy")
	}
	if configuration.Deployer.Transport != "scp" && configuration.Deployer.Transport != "sftp" {
		return nil, fmt.Errorf("deployer.transport must be scp or sftp")
	}
	if err := configuration.Retention.Validate(); err != nil {
		return nil, err
	}
	if err := configuration.Zitadel.Validate(); err != nil {
		return nil, err
	}
	if err := configuration.Gitea.Validate(); err != nil {
		return nil, err
	}
	if err := configuration.Notifications.LoadSecrets(); err != nil {
		return nil, err
	}
	return configuration, nil
}

// Validate проверяет обязательные параметры публичного клиента Zitadel Device Flow.
func (settings Zitadel) Validate() error {
	if !settings.Enabled {
		return nil
	}
	if settings.ClientID == "" || strings.TrimSpace(settings.ClientID) != settings.ClientID {
		return fmt.Errorf("zitadel.client_id is required")
	}
	if err := ValidateZitadelURL(settings.Issuer); err != nil {
		return err
	}
	issuer, _ := url.Parse(settings.Issuer)
	if issuer.RawQuery != "" || strings.HasSuffix(settings.Issuer, "/") {
		return fmt.Errorf("zitadel.issuer must not contain a query or trailing slash")
	}
	return settings.validateRoles()
}

// ValidateZitadelURL разрешает HTTPS и локальный HTTP для разработки, исключая встроенные credentials.
func ValidateZitadelURL(value string) error {
	endpoint, err := url.Parse(value)
	if err != nil || endpoint.Host == "" || endpoint.User != nil || endpoint.Fragment != "" {
		return fmt.Errorf("invalid Zitadel URL")
	}
	address := net.ParseIP(endpoint.Hostname())
	loopback := endpoint.Hostname() == "localhost" || (address != nil && address.IsLoopback())
	if endpoint.Scheme != "https" && !(endpoint.Scheme == "http" && loopback) {
		return fmt.Errorf("Zitadel requires HTTPS (HTTP is allowed only on loopback)")
	}
	return nil
}
