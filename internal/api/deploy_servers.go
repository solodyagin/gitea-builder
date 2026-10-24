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

// deployServers возвращает каталог серверов с учётом доступности для личных проектов.
func (serverAPI *API) deployServers(requestContext *gin.Context) {
	var servers []storage.DeployServer
	query := serverAPI.DB
	if currentUser(requestContext).Role != "admin" {
		query = query.Where("allow_personal_projects = ?", true)
	}
	if err := query.Order("name").Find(&servers).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	requestContext.JSON(200, gin.H{"items": servers})
}

// saveDeployServer проверяет настройки сервера и ключи, затем сохраняет зашифрованные секреты.
func (serverAPI *API) saveDeployServer(requestContext *gin.Context) {
	serverAPI.serversMu.Lock()
	defer serverAPI.serversMu.Unlock()
	var server storage.DeployServer
	originalKind := ""
	create := requestContext.Param("id") == ""
	if !create {
		serverID, ok := id(requestContext, "id")
		if !ok {
			return
		}
		if err := serverAPI.DB.First(&server, serverID).Error; err != nil {
			dbError(requestContext, err)
			return
		}
	}
	originalKind = server.Kind
	var fields map[string]json.RawMessage
	if requestContext.ShouldBindJSON(&fields) != nil {
		fail(requestContext, 400, "invalid server")
		return
	}
	auditFields(requestContext, fields)
	for field := range fields {
		switch field {
		case "kind", "s3_bucket", "s3_region", "s3_endpoint", "s3_path_style", "s3_access_key", "s3_secret_key", "s3_session_token", "name", "host", "port", "user", "ssh_key", "host_key", "allow_personal_projects":
		default:
			fail(requestContext, 400, "unknown server field")
			return
		}
	}
	var key string
	if raw, ok := fields["ssh_key"]; ok {
		if json.Unmarshal(raw, &key) != nil {
			fail(requestContext, 400, "invalid SSH key")
			return
		}
		delete(fields, "ssh_key")
	}
	s3Secrets := map[string]string{}
	for _, field := range []string{"s3_access_key", "s3_secret_key", "s3_session_token"} {
		if raw, ok := fields[field]; ok {
			var value string
			if string(raw) == "null" || json.Unmarshal(raw, &value) != nil {
				fail(requestContext, 400, "invalid S3 credentials")
				return
			}
			s3Secrets[field] = value
			delete(fields, field)
		}
	}
	raw, _ := json.Marshal(fields)
	if json.Unmarshal(raw, &server) != nil {
		fail(requestContext, 400, "invalid server")
		return
	}
	if server.Kind == "" {
		server.Kind = "ssh"
	}
	if !create && server.Kind != originalKind {
		fail(requestContext, 400, "deployment type cannot be changed; create a new destination")
		return
	}
	if server.Kind != "ssh" && server.Kind != "s3" {
		fail(requestContext, 400, "invalid deployment type")
		return
	}
	server.Name = strings.TrimSpace(server.Name)
	if server.Kind == "s3" {
		if err := validateS3Server(&server, s3Secrets, serverAPI.Config.SecretKey); err != nil {
			fail(requestContext, 400, err.Error())
			return
		}
	} else {
		server.Host = strings.TrimSpace(server.Host)
		server.User = strings.TrimSpace(server.User)
		server.HostKey = strings.TrimSpace(server.HostKey)
		if server.Port == 0 && create {
			server.Port = 22
		}
		hostOK := net.ParseIP(server.Host) != nil || regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9.-]*[a-zA-Z0-9])?$`).MatchString(server.Host)
		if server.Name == "" || len(server.Name) > 100 || !hostOK || server.Port < 1 || server.Port > 65535 || !regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*\$?$`).MatchString(server.User) {
			fail(requestContext, 400, "name, host, port (1–65535) and SSH user required")
			return
		}
		if server.HostKey != "" {
			_, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(server.HostKey))
			if err != nil || len(strings.TrimSpace(string(rest))) != 0 {
				fail(requestContext, 400, "host_key must be one OpenSSH public key (type and base64)")
				return
			}
		}
		if key != "" {
			signer, err := ssh.ParsePrivateKey([]byte(key))
			if err != nil {
				fail(requestContext, 400, "invalid private key; use an unencrypted ed25519 or RSA-4096 key")
				return
			}
			pub := signer.PublicKey()
			valid := pub.Type() == "ssh-ed25519"
			if pub.Type() == "ssh-rsa" {
				if cryptoPublicKey, ok := pub.(ssh.CryptoPublicKey); ok {
					if rsaKey, ok := cryptoPublicKey.CryptoPublicKey().(*rsa.PublicKey); ok {
						valid = rsaKey.N.BitLen() >= 4096
					}
				}
			}
			if !valid {
				fail(requestContext, 400, "only ed25519 or RSA keys of at least 4096 bits supported")
				return
			}
			server.SSHKey, err = storage.Encrypt(serverAPI.Config.SecretKey, key)
			if err != nil {
				dbError(requestContext, err)
				return
			}
		}
		if server.SSHKey == "" {
			fail(requestContext, 400, "SSH private key required")
			return
		}
	}
	if !create && !server.AllowPersonalProjects {
		var personalProjectCount int64
		if err := serverAPI.DB.Model(&storage.Project{}).Where("deploy_server_id = ? AND owner_id IS NOT NULL", server.ID).Count(&personalProjectCount).Error; err != nil {
			dbError(requestContext, err)
			return
		}
		used, err := storage.DeployTargetReferences(serverAPI.DB, server.ID, true)
		if err != nil {
			dbError(requestContext, err)
			return
		}
		if personalProjectCount > 0 || used {
			fail(requestContext, 409, "server is used by personal projects; detach it first")
			return
		}
	}
	if err := serverAPI.DB.Save(&server).Error; err != nil {
		fail(requestContext, 409, "server could not be saved; name must be unique")
		return
	}
	requestContext.Set("audit_resource_id", server.ID)
	requestContext.JSON(200, server)
}

// deleteDeployServer удаляет сервер, только если проекты и цели деплоя на него не ссылаются.
func (serverAPI *API) deleteDeployServer(requestContext *gin.Context) {
	serverAPI.serversMu.Lock()
	defer serverAPI.serversMu.Unlock()
	serverID, ok := id(requestContext, "id")
	if !ok {
		return
	}
	used, err := storage.DeployTargetReferences(serverAPI.DB, serverID, false)
	if err != nil {
		dbError(requestContext, err)
		return
	}
	if used {
		fail(requestContext, 409, "server is used by deployment targets; detach it first")
		return
	}
	result := serverAPI.DB.Delete(&storage.DeployServer{}, serverID)
	if result.Error != nil {
		fail(requestContext, 409, "server is used by projects; detach it first")
		return
	}
	if result.RowsAffected == 0 {
		fail(requestContext, 404, "not found")
		return
	}
	requestContext.Status(204)
}
