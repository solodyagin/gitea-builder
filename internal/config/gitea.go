package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var repositoryName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*/[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

type Gitea struct {
	Enabled      bool     `yaml:"enabled"`
	URL          string   `yaml:"url"`
	BuilderURL   string   `yaml:"builder_url"`
	Repositories []string `yaml:"repositories"`
	Token        string   `yaml:"-" json:"-"`
}

// Validate проверяет явно разрешённый сервер и репозитории; токен поступает только из окружения или secret-файла.
func (settings Gitea) Validate() error {
	if !settings.Enabled {
		return nil
	}
	for _, value := range []string{settings.URL, settings.BuilderURL} {
		endpoint, err := url.Parse(value)
		if err != nil || endpoint.Host == "" || endpoint.Hostname() == "" || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" || endpoint.RawPath != "" || strings.ContainsAny(value, "\\\r\n\t ") {
			return fmt.Errorf("gitea requires HTTP(S) URLs without credentials, query or fragment")
		}
		for _, segment := range strings.Split(endpoint.Path, "/") {
			if segment == "." || segment == ".." {
				return fmt.Errorf("gitea URL must not contain relative path segments")
			}
		}
	}
	if settings.Token == "" || strings.ContainsAny(settings.Token, "\r\n\t ") {
		return fmt.Errorf("GITEA_TOKEN or GITEA_TOKEN_FILE must contain a token without whitespace")
	}
	if len(settings.Repositories) == 0 {
		return fmt.Errorf("gitea.repositories must explicitly allow at least one owner/repository")
	}
	for _, repository := range settings.Repositories {
		if !repositoryName.MatchString(repository) {
			return fmt.Errorf("invalid gitea repository name")
		}
	}
	return nil
}

// Repository принимает только HTTP(S) clone URL доверенного сервера и явно разрешённого репозитория.
func (settings Gitea) Repository(cloneURL string) (string, bool) {
	base, baseErr := url.Parse(settings.URL)
	repositoryURL, err := url.Parse(cloneURL)
	if baseErr != nil || base == nil || err != nil || repositoryURL.User != nil || repositoryURL.Scheme != base.Scheme || !strings.EqualFold(repositoryURL.Host, base.Host) || repositoryURL.RawQuery != "" || repositoryURL.ForceQuery || repositoryURL.Fragment != "" || repositoryURL.RawPath != "" {
		return "", false
	}
	prefix := strings.TrimRight(base.Path, "/") + "/"
	if !strings.HasPrefix(repositoryURL.Path, prefix) {
		return "", false
	}
	repository := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(repositoryURL.Path, prefix), "/"), ".git")
	if !repositoryName.MatchString(repository) {
		return "", false
	}
	for _, allowed := range settings.Repositories {
		if strings.EqualFold(repository, allowed) {
			return repository, true
		}
	}
	return "", false
}
