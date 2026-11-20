package storage

import (
	"errors"
	"net/url"
	"time"
)

type HealthCheck struct {
	URL            string `json:"url"`
	ExpectedStatus int    `json:"expected_status"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	Successes      int    `json:"successes"`
}

// ValidateHealthCheck ограничивает HTTP-проверки и запрещает секреты в URL.
func ValidateHealthCheck(check *HealthCheck) error {
	if check == nil {
		return nil
	}
	parsed, err := url.Parse(check.URL)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || len(check.URL) > 2048 {
		return errors.New("health check requires HTTP(S) URL without credentials, query or fragment")
	}
	if check.ExpectedStatus < 200 || check.ExpectedStatus > 599 || check.TimeoutSeconds < 1 || check.TimeoutSeconds > 300 || check.Successes < 1 || check.Successes > 10 {
		return errors.New("health check requires status 200–599, timeout 1–300 seconds and 1–10 successes")
	}
	return nil
}

type Artifact struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// ReleaseHAProxy фиксирует назначение прокси без SSH-ключей.
type ReleaseHAProxy struct {
	HAProxyTarget
	Host string `json:"host"`
	Port int    `json:"port"`
	User string `json:"user"`
}

type ReleaseTarget struct {
	HAProxyTargets []ReleaseHAProxy `json:"haproxy_targets,omitempty"`
	HAProxy        *HAProxyTarget   `json:"haproxy,omitempty"`
	ProxyHost      string           `json:"proxy_host,omitempty"`
	ProxyPort      int              `json:"proxy_port,omitempty"`
	ProxyUser      string           `json:"proxy_user,omitempty"`
	ServerID       *uint            `json:"server_id"`
	Host           string           `json:"host"`
	Port           int              `json:"port"`
	User           string           `json:"user"`
	DeployPath     string           `json:"deploy_path"`
	Artifact       string           `json:"artifact"`
	ServiceName    string           `json:"service_name"`
	Rootless       bool             `json:"rootless"`
	Status         string           `json:"status"`
}

type Release struct {
	Environment        string          `json:"environment"`
	Pinned             bool            `json:"pinned"`
	ArtifactsExpiredAt *time.Time      `json:"artifacts_expired_at"`
	ID                 uint            `json:"id" gorm:"primaryKey"`
	ProjectID          uint            `json:"project_id"`
	BuildID            uint            `json:"build_id"`
	ArtifactBuildID    uint            `json:"artifact_build_id"`
	SourceReleaseID    *uint           `json:"source_release_id"`
	CommitSHA          string          `json:"commit_sha"`
	Status             string          `json:"status"`
	Artifacts          []Artifact      `json:"artifacts" gorm:"serializer:json"`
	Targets            []ReleaseTarget `json:"targets" gorm:"serializer:json"`
	CreatedAt          time.Time       `json:"created_at"`
	FinishedAt         *time.Time      `json:"finished_at"`
}

// NormalizeHAProxies приводит снимки к сравнению назначений без политики ошибок.
func (target *ReleaseTarget) NormalizeHAProxies() {
	if len(target.HAProxyTargets) == 0 && target.HAProxy != nil {
		target.HAProxyTargets = []ReleaseHAProxy{{HAProxyTarget: *target.HAProxy, Host: target.ProxyHost, Port: target.ProxyPort, User: target.ProxyUser}}
	}
	// Копия защищает исходный снимок релиза при нормализации для сравнения.
	target.HAProxyTargets = append([]ReleaseHAProxy(nil), target.HAProxyTargets...)
	for index := range target.HAProxyTargets {
		target.HAProxyTargets[index].IgnoreErrors = nil
	}
	target.HAProxy = nil
	target.ProxyHost, target.ProxyPort, target.ProxyUser = "", 0, ""
}
