package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"gitea-builder/internal/storage"
)

func connectionKey(t *testing.T) (ssh.Signer, string) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "test")
	if err != nil {
		t.Fatal(err)
	}
	return signer, string(pem.EncodeToMemory(block))
}

func TestDeployServerConnection(t *testing.T) {
	api, handler, _, admin := fixture(t)
	signer, key := connectionKey(t)
	wrongSigner, wrongKey := connectionKey(t)
	config := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, public ssh.PublicKey) (*ssh.Permissions, error) {
		if string(public.Marshal()) != string(signer.PublicKey().Marshal()) {
			return nil, errors.New("denied")
		}
		return nil, nil
	}}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	var sessions atomic.Int32
	var closed atomic.Int32
	workers.Add(1)
	go func() {
		defer workers.Done()
		for {
			socket, err := listener.Accept()
			if err != nil {
				return
			}
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer socket.Close()
				socket.SetDeadline(time.Now().Add(5 * time.Second))
				connection, channels, requests, err := ssh.NewServerConn(socket, config)
				if err != nil {
					return
				}
				defer connection.Close()
				go ssh.DiscardRequests(requests)
				for channel := range channels {
					sessions.Add(1)
					channel.Reject(ssh.Prohibited, "no sessions")
				}
				closed.Add(1)
			}()
		}
	}()
	t.Cleanup(func() { listener.Close(); workers.Wait() })
	port := listener.Addr().(*net.TCPAddr).Port
	payload := map[string]any{"host": "127.0.0.1", "port": port, "user": "deploy", "ssh_key": key, "host_key": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))}
	encode := func(value any) string {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	const endpoint = "/api/deploy-servers/test"
	for _, role := range []string{"viewer", "developer"} {
		_, token := permissionUser(t, api, storage.User{Username: "check-" + role, Role: role})
		if response := req(handler, "POST", endpoint, token, encode(payload)); response.Code != 403 {
			t.Fatal(response.Code, response.Body.String())
		}
	}
	if response := req(handler, "POST", endpoint, "", encode(payload)); response.Code != 401 {
		t.Fatal(response.Code)
	}
	if response := req(handler, "POST", endpoint, admin, encode(payload)); response.Code != 204 {
		t.Fatal(response.Code, response.Body.String())
	}
	var count int64
	api.DB.Model(&storage.DeployServer{}).Count(&count)
	if count != 0 {
		t.Fatal("test saved a server")
	}
	payload["ssh_key"] = wrongKey
	if response := req(handler, "POST", endpoint, admin, encode(payload)); response.Code != 502 || strings.Contains(response.Body.String(), "PRIVATE") {
		t.Fatal(response.Code, response.Body.String())
	}
	payload["ssh_key"] = key
	payload["host_key"] = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(wrongSigner.PublicKey())))
	if response := req(handler, "POST", endpoint, admin, encode(payload)); response.Code != 502 {
		t.Fatal(response.Code)
	}
	payload["host_key"] = ""
	api.Config.Deployer.StrictHostKey = false
	api.Config.Deployer.KnownHostsPath = filepath.Join(t.TempDir(), "known_hosts")
	if response := req(handler, "POST", endpoint, admin, encode(payload)); response.Code != 502 {
		t.Fatal("missing known_hosts accepted", response.Code)
	}
	line := knownhosts.Line([]string{listener.Addr().String()}, signer.PublicKey()) + "\n"
	if err := os.WriteFile(api.Config.Deployer.KnownHostsPath, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if response := req(handler, "POST", endpoint, admin, encode(payload)); response.Code != 204 {
		t.Fatal(response.Code, response.Body.String())
	}
	payload["name"] = "Connection test"
	response := req(handler, "POST", "/api/deploy-servers", admin, encode(payload))
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var saved storage.DeployServer
	json.Unmarshal(response.Body.Bytes(), &saved)
	api.DB.First(&saved, saved.ID)
	savedEndpoint := fmt.Sprintf("/api/deploy-servers/%d/test", saved.ID)
	for _, body := range []string{`{}`, `{"ssh_key":""}`, encode(map[string]any{"host_key": string(ssh.MarshalAuthorizedKey(signer.PublicKey())), "ssh_key": key})} {
		if response := req(handler, "POST", savedEndpoint, admin, body); response.Code != 204 {
			t.Fatal(response.Code, response.Body.String())
		}
	}
	if response := req(handler, "POST", savedEndpoint, admin, encode(map[string]any{"ssh_key": wrongKey})); response.Code != 502 {
		t.Fatal(response.Code)
	}
	var after storage.DeployServer
	api.DB.First(&after, saved.ID)
	if after != saved {
		t.Fatal("connection test changed saved parameters")
	}
	for _, body := range []string{`null`, `{}`, `{"kind":"s3"}`, `{"ssh_key":null}`, `{"host":42}`, `{"port":65536}`, `{"host_key":"bad"}`, `{"ssh_key":"bad"}`} {
		if response := req(handler, "POST", endpoint, admin, body); response.Code != 400 {
			t.Fatal(body, response.Code)
		}
	}
	if response := req(handler, "POST", "/api/deploy-servers/999/test", admin, `{}`); response.Code != 404 {
		t.Fatal(response.Code)
	}
	api.DB.Model(&saved).Update("kind", "s3")
	if response := req(handler, "POST", savedEndpoint, admin, `{}`); response.Code != 400 {
		t.Fatal(response.Code)
	}
	listener.Close()
	workers.Wait()
	if sessions.Load() != 0 || closed.Load() != 5 {
		t.Fatal("unexpected SSH sessions or unclosed connections", sessions.Load(), closed.Load())
	}
	var events []storage.AuditEvent
	api.DB.Where("action = ?", "deploy_server.test").Find(&events)
	if len(events) == 0 {
		t.Fatal("test action missing in audit")
	}
	encoded := encode(events)
	if strings.Contains(encoded, "PRIVATE") || strings.Contains(encoded, "host_key") {
		t.Fatal("credentials leaked into audit")
	}
}

func TestDeployServerConnectionDeadline(t *testing.T) {
	_, handler, _, admin := fixture(t)
	signer, key := connectionKey(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		socket, err := listener.Accept()
		if err != nil {
			return
		}
		defer socket.Close()
		// Читаем banner клиента, но не отвечаем: проверяем отмену зависшего handshake.
		buffer := make([]byte, 1024)
		for {
			if _, err := socket.Read(buffer); err != nil {
				return
			}
		}
	}()
	payload, err := json.Marshal(map[string]any{"host": "127.0.0.1", "port": listener.Addr().(*net.TCPAddr).Port, "user": "deploy", "ssh_key": key, "host_key": string(ssh.MarshalAuthorizedKey(signer.PublicKey()))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	request := httptest.NewRequest(http.MethodPost, "/api/deploy-servers/test", strings.NewReader(string(payload))).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer "+admin)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 504 {
		t.Fatal(response.Code, response.Body.String())
	}
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("cancelled SSH connection not closed")
	}
}
