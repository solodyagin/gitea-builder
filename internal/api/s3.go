package api

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"

	"gitea-builder/internal/storage"
)

func validateS3Server(s *storage.DeployServer, secrets map[string]string, key []byte) error {
	s.S3Bucket = strings.TrimSpace(s.S3Bucket)
	s.S3Region = strings.TrimSpace(s.S3Region)
	s.S3Endpoint = strings.TrimSpace(s.S3Endpoint)
	if s.Name == "" || len(s.Name) > 100 {
		return errors.New("name required (max 100 characters)")
	}
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`).MatchString(s.S3Bucket) || strings.Contains(s.S3Bucket, "..") || net.ParseIP(s.S3Bucket) != nil {
		return errors.New("invalid S3 bucket name")
	}
	if !regexp.MustCompile(`^[a-zA-Z0-9-]{1,64}$`).MatchString(s.S3Region) {
		return errors.New("S3 region required")
	}
	if s.S3Endpoint != "" {
		u, err := url.Parse(s.S3Endpoint)
		if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
			return errors.New("S3 endpoint must be HTTP(S) without credentials, path or query")
		}
	}
	for field, dest := range map[string]*string{"s3_access_key": &s.S3AccessKey, "s3_secret_key": &s.S3SecretKey, "s3_session_token": &s.S3SessionToken} {
		value, present := secrets[field]
		if !present || (value == "" && field != "s3_session_token") {
			continue
		}
		if value == "" {
			*dest = ""
			continue
		}
		encrypted, err := storage.Encrypt(key, value)
		if err != nil {
			return errors.New("could not encrypt S3 credentials")
		}
		*dest = encrypted
	}
	if s.S3AccessKey == "" || s.S3SecretKey == "" {
		return errors.New("S3 access key and secret key required")
	}
	// S3 destinations never fall back to global SSH credentials.
	s.Host, s.User, s.SSHKey, s.HostKey = "", "", "", ""
	s.Port = 22
	return nil
}
