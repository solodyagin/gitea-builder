package config

import (
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server struct {
		Host         string
		Port         int
		CORSOrigins  []string      `yaml:"cors_origins"`
		JWTSecret    string        `yaml:"jwt_secret"`
		AccessTTL    time.Duration `yaml:"access_token_ttl"`
		RefreshTTL   time.Duration `yaml:"refresh_token_ttl"`
		SecureCookie bool          `yaml:"secure_cookie"`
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
		Image         string
		ContainerUser string `yaml:"container_user"`
		Workdir       string
		ArtifactsDir  string `yaml:"artifacts_dir"`
		EnableCache   bool   `yaml:"enable_cache"`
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

func Load(path string) (*Config, error) {
	c := new(Config)
	c.Server.Host = "0.0.0.0"
	c.Server.Port = 8080
	c.Server.AccessTTL = 15 * time.Minute
	c.Server.RefreshTTL = 7 * 24 * time.Hour
	c.Database.Driver = "sqlite"
	c.Database.DSN = "./data/builder.db"
	c.Queue.MaxConcurrent = 2
	c.Queue.TaskTimeout = 30 * time.Minute
	c.Queue.DedupeStrategy = "replace"
	c.Builder.Image = "ubuntu:22.04"
	c.Builder.DockerHost = "unix:///var/run/docker.sock"
	c.Builder.ContainerUser = "root"
	c.Builder.ArtifactsDir = "./data/artifacts"
	c.Builder.Workdir = "./data/builds"
	c.Builder.EnableCache = true
	c.Deployer.StrictHostKey = true
	c.Deployer.Transport = "scp"
	c.Logging.Dir = "./data/logs"
	c.Logging.Level = "info"
	c.Logging.Format = "json"
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	if e = yaml.Unmarshal(b, c); e != nil {
		return nil, e
	}
	for _, name := range []string{"JWT_SECRET", "SECRET_KEY"} {
		if os.Getenv(name) == "" && os.Getenv(name+"_FILE") != "" {
			value, e := os.ReadFile(os.Getenv(name + "_FILE"))
			if e != nil {
				return nil, e
			}
			if e = os.Setenv(name, strings.TrimSpace(string(value))); e != nil {
				return nil, e
			}
		}
	}
	if s := os.Getenv("JWT_SECRET"); s != "" {
		c.Server.JWTSecret = s
	}
	if s := os.Getenv("DATABASE_DSN"); s != "" {
		c.Database.DSN = s
	}
	if s := os.Getenv("BUILDER_NETWORK"); s != "" {
		c.Builder.Network = s
	}
	if s := os.Getenv("DATABASE_DRIVER"); s != "" {
		c.Database.Driver = s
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
		c.Database.DSN += " password=" + password
	}
	c.SecretKey, e = hex.DecodeString(os.Getenv("SECRET_KEY"))
	if e != nil || len(c.SecretKey) != 32 {
		return nil, fmt.Errorf("SECRET_KEY must be 64 hex characters (32 bytes)")
	}
	if len(c.Server.JWTSecret) < 32 {
		return nil, fmt.Errorf("JWT_SECRET must contain at least 32 characters")
	}
	if c.Queue.MaxConcurrent < 1 || c.Queue.MaxConcurrent > 32 || c.Queue.TaskTimeout <= 0 {
		return nil, fmt.Errorf("invalid queue limits")
	}
	if c.Server.AccessTTL <= 0 || c.Server.RefreshTTL <= 0 {
		return nil, fmt.Errorf("invalid token TTL")
	}
	if c.Queue.DedupeStrategy != "replace" && c.Queue.DedupeStrategy != "skip" && c.Queue.DedupeStrategy != "parallel" {
		return nil, fmt.Errorf("invalid dedupe strategy")
	}
	if c.Deployer.Transport != "scp" && c.Deployer.Transport != "sftp" {
		return nil, fmt.Errorf("deployer.transport must be scp or sftp")
	}
	return c, nil
}
