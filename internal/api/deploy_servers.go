package api

import (
	"crypto/rsa"
	"encoding/json"
	"net"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/ssh"

	"gitea-builder/internal/storage"
)

func (a *API) deployServers(c *gin.Context) {
	var servers []storage.DeployServer
	q := a.DB
	if currentUser(c).Role != "admin" {
		q = q.Where("allow_personal_projects = ?", true)
	}
	if e := q.Order("name").Find(&servers).Error; e != nil {
		dbError(c, e)
		return
	}
	c.JSON(200, gin.H{"items": servers})
}

func (a *API) saveDeployServer(c *gin.Context) {
	a.serversMu.Lock()
	defer a.serversMu.Unlock()
	var s storage.DeployServer
	originalKind := ""
	create := c.Param("id") == ""
	if !create {
		sid, ok := id(c, "id")
		if !ok {
			return
		}
		if e := a.DB.First(&s, sid).Error; e != nil {
			dbError(c, e)
			return
		}
	}
	originalKind = s.Kind
	var fields map[string]json.RawMessage
	if c.ShouldBindJSON(&fields) != nil {
		fail(c, 400, "invalid server")
		return
	}
	for field := range fields {
		switch field {
		case "kind", "s3_bucket", "s3_region", "s3_endpoint", "s3_path_style", "s3_access_key", "s3_secret_key", "s3_session_token", "name", "host", "port", "user", "ssh_key", "host_key", "allow_personal_projects":
		default:
			fail(c, 400, "unknown server field")
			return
		}
	}
	var key string
	if raw, ok := fields["ssh_key"]; ok {
		if json.Unmarshal(raw, &key) != nil {
			fail(c, 400, "invalid SSH key")
			return
		}
		delete(fields, "ssh_key")
	}
	s3Secrets := map[string]string{}
	for _, field := range []string{"s3_access_key", "s3_secret_key", "s3_session_token"} {
		if raw, ok := fields[field]; ok {
			var value string
			if string(raw) == "null" || json.Unmarshal(raw, &value) != nil {
				fail(c, 400, "invalid S3 credentials")
				return
			}
			s3Secrets[field] = value
			delete(fields, field)
		}
	}
	raw, _ := json.Marshal(fields)
	if json.Unmarshal(raw, &s) != nil {
		fail(c, 400, "invalid server")
		return
	}
	if s.Kind == "" {
		s.Kind = "ssh"
	}
	if !create && s.Kind != originalKind {
		fail(c, 400, "deployment type cannot be changed; create a new destination")
		return
	}
	if s.Kind != "ssh" && s.Kind != "s3" {
		fail(c, 400, "invalid deployment type")
		return
	}
	s.Name = strings.TrimSpace(s.Name)
	if s.Kind == "s3" {
		if err := validateS3Server(&s, s3Secrets, a.Config.SecretKey); err != nil {
			fail(c, 400, err.Error())
			return
		}
	} else {
		s.Host = strings.TrimSpace(s.Host)
		s.User = strings.TrimSpace(s.User)
		s.HostKey = strings.TrimSpace(s.HostKey)
		if s.Port == 0 && create {
			s.Port = 22
		}
		hostOK := net.ParseIP(s.Host) != nil || regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9.-]*[a-zA-Z0-9])?$`).MatchString(s.Host)
		if s.Name == "" || len(s.Name) > 100 || !hostOK || s.Port < 1 || s.Port > 65535 || !regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*\$?$`).MatchString(s.User) {
			fail(c, 400, "name, host, port (1–65535) and SSH user required")
			return
		}
		if s.HostKey != "" {
			_, _, _, rest, e := ssh.ParseAuthorizedKey([]byte(s.HostKey))
			if e != nil || len(strings.TrimSpace(string(rest))) != 0 {
				fail(c, 400, "host_key must be one OpenSSH public key (type and base64)")
				return
			}
		}
		if key != "" {
			signer, e := ssh.ParsePrivateKey([]byte(key))
			if e != nil {
				fail(c, 400, "invalid private key; use an unencrypted ed25519 or RSA-4096 key")
				return
			}
			pub := signer.PublicKey()
			valid := pub.Type() == "ssh-ed25519"
			if pub.Type() == "ssh-rsa" {
				if k, ok := pub.(ssh.CryptoPublicKey); ok {
					if rsaKey, ok := k.CryptoPublicKey().(*rsa.PublicKey); ok {
						valid = rsaKey.N.BitLen() >= 4096
					}
				}
			}
			if !valid {
				fail(c, 400, "only ed25519 or RSA keys of at least 4096 bits supported")
				return
			}
			s.SSHKey, e = storage.Encrypt(a.Config.SecretKey, key)
			if e != nil {
				dbError(c, e)
				return
			}
		}
		if s.SSHKey == "" {
			fail(c, 400, "SSH private key required")
			return
		}
	}
	if !create && !s.AllowPersonalProjects {
		var n int64
		if e := a.DB.Model(&storage.Project{}).Where("deploy_server_id = ? AND owner_id IS NOT NULL", s.ID).Count(&n).Error; e != nil {
			dbError(c, e)
			return
		}
		if n > 0 {
			fail(c, 409, "server is used by personal projects; detach it first")
			return
		}
	}
	if e := a.DB.Save(&s).Error; e != nil {
		fail(c, 409, "server could not be saved; name must be unique")
		return
	}
	c.JSON(200, s)
}

func (a *API) deleteDeployServer(c *gin.Context) {
	a.serversMu.Lock()
	defer a.serversMu.Unlock()
	sid, ok := id(c, "id")
	if !ok {
		return
	}
	r := a.DB.Delete(&storage.DeployServer{}, sid)
	if r.Error != nil {
		fail(c, 409, "server is used by projects; detach it first")
		return
	}
	if r.RowsAffected == 0 {
		fail(c, 404, "not found")
		return
	}
	c.Status(204)
}
