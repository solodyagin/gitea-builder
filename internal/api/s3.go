package api

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"

	"gitea-builder/internal/storage"
)

// validateS3Server проверяет S3-настройки и шифрует переданные учётные данные.
func validateS3Server(server *storage.DeployServer, secrets map[string]string, key []byte) error {
	server.S3Bucket = strings.TrimSpace(server.S3Bucket)
	server.S3Region = strings.TrimSpace(server.S3Region)
	server.S3Endpoint = strings.TrimSpace(server.S3Endpoint)
	if server.Name == "" || len(server.Name) > 100 {
		return errors.New("name required (max 100 characters)")
	}
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`).MatchString(server.S3Bucket) || strings.Contains(server.S3Bucket, "..") || net.ParseIP(server.S3Bucket) != nil {
		return errors.New("invalid S3 bucket name")
	}
	if !regexp.MustCompile(`^[a-zA-Z0-9-]{1,64}$`).MatchString(server.S3Region) {
		return errors.New("S3 region required")
	}
	if server.S3Endpoint != "" {
		endpointURL, err := url.Parse(server.S3Endpoint)
		if err != nil || endpointURL.Hostname() == "" || (endpointURL.Scheme != "https" && endpointURL.Scheme != "http") || endpointURL.User != nil || endpointURL.RawQuery != "" || endpointURL.Fragment != "" || (endpointURL.Path != "" && endpointURL.Path != "/") {
			return errors.New("S3 endpoint must be HTTP(S) without credentials, path or query")
		}
	}
	for field, destination := range map[string]*string{"s3_access_key": &server.S3AccessKey, "s3_secret_key": &server.S3SecretKey, "s3_session_token": &server.S3SessionToken} {
		value, present := secrets[field]
		if !present || (value == "" && field != "s3_session_token") {
			continue
		}
		if value == "" {
			*destination = ""
			continue
		}
		encrypted, err := storage.Encrypt(key, value)
		if err != nil {
			return errors.New("could not encrypt S3 credentials")
		}
		*destination = encrypted
	}
	if server.S3AccessKey == "" || server.S3SecretKey == "" {
		return errors.New("S3 access key and secret key required")
	}
	// S3 destinations never fall back to global SSH credentials.
	server.Host, server.User, server.SSHKey, server.HostKey = "", "", "", ""
	server.Port = 22
	return nil
}
