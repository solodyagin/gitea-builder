package storage

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

// GitCredentials содержит привязанные к URL данные на время Git-операций в контейнере.
type GitCredentials struct {
	RepositoryURL string `json:"repository_url"`
	Username      string `json:"username"`
	Token         string `json:"token"`
}

// MarshalJSON возвращает признак настройки Git, скрывая зашифрованные credentials, в том числе во вложенных проектах.
func (project Project) MarshalJSON() ([]byte, error) {
	type projectFields Project
	return json.Marshal(struct {
		projectFields
		GitCredentialsConfigured bool `json:"git_credentials_configured"`
	}{projectFields: projectFields(project), GitCredentialsConfigured: project.GitCredentials != ""})
}

// SealGitCredentials проверяет и шифрует credentials вместе с URL, запрещая их перенос на другой репозиторий.
func SealGitCredentials(key []byte, repositoryURL, username, token string) (string, error) {
	credentials := GitCredentials{RepositoryURL: repositoryURL, Username: username, Token: token}
	if err := credentials.validate(repositoryURL); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(credentials)
	if err != nil {
		return "", err
	}
	return Encrypt(key, string(encoded))
}

// OpenGitCredentials расшифровывает данные только для исходного URL; ошибки не содержат секретов.
func OpenGitCredentials(key []byte, project Project) (GitCredentials, error) {
	var credentials GitCredentials
	plaintext, err := Decrypt(key, project.GitCredentials)
	if err != nil || json.Unmarshal([]byte(plaintext), &credentials) != nil || credentials.validate(project.RepoURL) != nil {
		return GitCredentials{}, errors.New("Git credentials unavailable or repository URL changed")
	}
	return credentials, nil
}

// validate отклоняет неоднозначные HTTP URL и значения, несовместимые с протоколом Git credentials.
func (credentials GitCredentials) validate(repositoryURL string) error {
	parsed, err := url.Parse(repositoryURL)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || credentials.RepositoryURL != repositoryURL || credentials.Username == "" || credentials.Token == "" || len(credentials.Username) > 1024 || len(credentials.Token) > 16384 || strings.ContainsAny(credentials.Username, ":\r\n\x00") || strings.ContainsAny(credentials.Token, "\r\n\x00") {
		return errors.New("invalid Git credentials")
	}
	return nil
}
