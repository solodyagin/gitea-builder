package api

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/ssh"

	"gitea-builder/internal/deployer"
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
	for field := range fields {
		switch field {
		case "description", "kind", "s3_bucket", "s3_region", "s3_endpoint", "s3_path_style", "s3_access_key", "s3_secret_key", "s3_session_token", "name", "host", "port", "user", "ssh_key", "host_key", "allow_personal_projects":
		default:
			fail(requestContext, 400, "unknown server field")
			return
		}
	}
	if raw, ok := fields["description"]; ok {
		if string(raw) == "null" || json.Unmarshal(raw, &server.Description) != nil {
			fail(requestContext, 400, "invalid server description")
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
		if server.Name == "" || len(server.Name) > 100 {
			fail(requestContext, 400, "name required (up to 100 characters)")
			return
		}
		if err := validateSSHServer(&server, key, create, serverAPI.Config.SecretKey); err != nil {
			fail(requestContext, 400, err.Error())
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

// validateSSHServer проверяет параметры SSH и шифрует новый ключ, сохраняя пустой при обновлении.
func validateSSHServer(server *storage.DeployServer, key string, create bool, secretKey []byte) error {
	server.Host = strings.TrimSpace(server.Host)
	server.User = strings.TrimSpace(server.User)
	server.HostKey = strings.TrimSpace(server.HostKey)
	if server.Port == 0 && create {
		server.Port = 22
	}
	hostOK := net.ParseIP(server.Host) != nil || regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9.-]*[a-zA-Z0-9])?$`).MatchString(server.Host)
	if !hostOK || server.Port < 1 || server.Port > 65535 || !regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*\$?$`).MatchString(server.User) {
		return errors.New("host, port (1–65535) and SSH user required")
	}
	if server.HostKey != "" {
		_, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(server.HostKey))
		if err != nil || len(strings.TrimSpace(string(rest))) != 0 {
			return errors.New("host_key must be one OpenSSH public key (type and base64)")
		}
	}
	if key != "" {
		signer, err := ssh.ParsePrivateKey([]byte(key))
		if err != nil {
			return errors.New("invalid private key; use an unencrypted ed25519 or RSA-4096 key")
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
			return errors.New("only ed25519 or RSA keys of at least 4096 bits supported")
		}
		server.SSHKey, err = storage.Encrypt(secretKey, key)
		if err != nil {
			return errors.New("could not prepare SSH key")
		}
	}
	if server.SSHKey == "" {
		return errors.New("SSH private key required")
	}
	return nil
}

// testDeployServer проверяет SSH-вход с временными параметрами, не изменяя каталог.
func (serverAPI *API) testDeployServer(requestContext *gin.Context) {
	requestContext.Header("Cache-Control", "no-store")
	server := storage.DeployServer{Kind: "ssh"}
	create := requestContext.Param("id") == ""
	if !create {
		serverID, ok := id(requestContext, "id")
		if !ok {
			return
		}
		if err := serverAPI.DB.WithContext(requestContext.Request.Context()).First(&server, serverID).Error; err != nil {
			dbError(requestContext, err)
			return
		}
		if server.Kind == "s3" {
			fail(requestContext, 400, "Проверка доступна только для SSH-серверов")
			return
		}
	}
	var fields map[string]json.RawMessage
	if requestContext.ShouldBindJSON(&fields) != nil || fields == nil {
		fail(requestContext, 400, "invalid SSH parameters")
		return
	}
	var key string
	for field, raw := range fields {
		if string(raw) == "null" {
			fail(requestContext, 400, "invalid SSH parameters")
			return
		}
		switch field {
		case "host", "port", "user", "host_key":
		case "ssh_key":
			if json.Unmarshal(raw, &key) != nil {
				fail(requestContext, 400, "invalid SSH key")
				return
			}
			delete(fields, field)
		default:
			fail(requestContext, 400, "unknown SSH parameter")
			return
		}
	}
	raw, _ := json.Marshal(fields)
	if json.Unmarshal(raw, &server) != nil {
		fail(requestContext, 400, "invalid SSH parameters")
		return
	}
	if err := validateSSHServer(&server, key, create, serverAPI.Config.SecretKey); err != nil {
		fail(requestContext, 400, err.Error())
		return
	}
	// Ненулевой указатель требует проверки host key даже для ещё не сохранённого сервера.
	project := storage.Project{DeployServerID: &server.ID, DeployHost: server.Host, DeployPort: server.Port, DeployUser: server.User, SSHKey: server.SSHKey, ServerHostKey: server.HostKey}
	ctx, cancel := context.WithTimeout(requestContext.Request.Context(), 30*time.Second)
	defer cancel()
	client := deployer.Client{Config: serverAPI.Config}
	if err := client.TestConnection(ctx, project); err != nil {
		var networkError net.Error
		if ctx.Err() != nil || (errors.As(err, &networkError) && networkError.Timeout()) {
			fail(requestContext, 504, "Время проверки SSH-соединения истекло")
		} else {
			fail(requestContext, 502, "Не удалось установить SSH-соединение: проверьте адрес, доступность сервера, учётные данные и host key")
		}
		return
	}
	requestContext.Status(204)
}
