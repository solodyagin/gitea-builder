package storage

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestGitCredentialsEncryptionBindingAndJSON(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 32)
	project := Project{RepoURL: "https://example.org/team/private.git"}
	encrypted, err := SealGitCredentials(key, project.RepoURL, "git-user", "test-token-!$'&é")
	if err != nil {
		t.Fatal(err)
	}
	project.GitCredentials = encrypted
	if strings.Contains(encrypted, "test-token") {
		t.Fatal("secret stored in plaintext")
	}
	credentials, err := OpenGitCredentials(key, project)
	if err != nil || credentials.Username != "git-user" || credentials.Token != "test-token-!$'&é" {
		t.Fatal("credentials roundtrip failed")
	}
	encoded, err := json.Marshal(Build{Project: project})
	if err != nil || !strings.Contains(string(encoded), `"git_credentials_configured":true`) || strings.Contains(string(encoded), encrypted) || strings.Contains(string(encoded), "git-user") || strings.Contains(string(encoded), "test-token") {
		t.Fatal("project JSON leaked credentials")
	}
	project.RepoURL = "https://other.example.org/repo.git"
	if _, err := OpenGitCredentials(key, project); err == nil {
		t.Fatal("credentials reused for another URL")
	}
	project.RepoURL = credentials.RepositoryURL
	if _, err := OpenGitCredentials(bytes.Repeat([]byte{8}, 32), project); err == nil {
		t.Fatal("incorrect encryption key accepted")
	}
	project.GitCredentials = "corrupt"
	if _, err := OpenGitCredentials(key, project); err == nil {
		t.Fatal("corrupt credentials accepted")
	}
}

func TestGitCredentialsValidation(t *testing.T) {
	for _, input := range []struct{ url, username, token string }{
		{"ssh://example.org/repo", "user", "token"},
		{"https://user:password@example.org/repo", "user", "token"},
		{"https://example.org/repo?token=secret", "user", "token"},
		{"https://example.org/repo#fragment", "user", "token"},
		{"https://example.org/repo", "", "token"},
		{"https://example.org/repo", "user", ""},
		{"https://example.org/repo", "user\nother", "token"},
		{"https://example.org/repo", "user:other", "token"},
		{"https://example.org/repo", "user", "token\r\ninjected"},
		{"https://example.org/repo", "user", strings.Repeat("x", 16385)},
	} {
		if _, err := SealGitCredentials(bytes.Repeat([]byte{9}, 32), input.url, input.username, input.token); err == nil {
			t.Fatal("invalid Git credentials accepted")
		}
	}
}
