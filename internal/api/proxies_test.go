package api

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"gitea-builder/internal/storage"
)

func TestTrustedProxyAuditIP(t *testing.T) {
	for _, test := range []struct {
		name, remote, forwarded, real, want string
		trusted                             []string
	}{
		{name: "disabled by default", remote: "127.0.0.1:1234", forwarded: "198.51.100.1", real: "198.51.100.2", want: "127.0.0.1"},
		{name: "empty list", trusted: []string{}, remote: "127.0.0.1:1234", forwarded: "198.51.100.1", want: "127.0.0.1"},
		{name: "trusted IPv4", trusted: []string{"127.0.0.1"}, remote: "127.0.0.1:1234", forwarded: "198.51.100.1", real: "198.51.100.2", want: "198.51.100.1"},
		{name: "trusted IPv6", trusted: []string{"::1"}, remote: "[::1]:1234", forwarded: "2001:db8::1", want: "2001:db8::1"},
		{name: "trusted CIDR", trusted: []string{"10.0.0.0/24"}, remote: "10.0.0.2:1234", forwarded: "198.51.100.1", want: "198.51.100.1"},
		{name: "trusted IPv6 CIDR", trusted: []string{"2001:db8::/64"}, remote: "[2001:db8::2]:1234", forwarded: "198.51.100.1", want: "198.51.100.1"},
		{name: "untrusted peer", trusted: []string{"10.0.0.0/24"}, remote: "10.0.1.2:1234", forwarded: "198.51.100.1", real: "198.51.100.2", want: "10.0.1.2"},
		{name: "trusted chain", trusted: []string{"127.0.0.1", "10.0.0.0/24"}, remote: "127.0.0.1:1234", forwarded: "198.51.100.1, 10.0.0.2", want: "198.51.100.1"},
		{name: "forged prefix", trusted: []string{"127.0.0.1"}, remote: "127.0.0.1:1234", forwarded: "203.0.113.9, 198.51.100.1", want: "198.51.100.1"},
		{name: "real IP fallback", trusted: []string{"127.0.0.1"}, remote: "127.0.0.1:1234", real: "198.51.100.2", want: "198.51.100.2"},
		{name: "invalid forwarded fallback", trusted: []string{"127.0.0.1"}, remote: "127.0.0.1:1234", forwarded: "invalid", real: "198.51.100.2", want: "198.51.100.2"},
		{name: "invalid headers", trusted: []string{"127.0.0.1"}, remote: "127.0.0.1:1234", forwarded: "invalid", real: "invalid", want: "127.0.0.1"},
		{name: "missing headers", trusted: []string{"127.0.0.1"}, remote: "127.0.0.1:1234", want: "127.0.0.1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			serverAPI, _, project, admin := fixture(t)
			serverAPI.Config.Server.TrustedProxies = test.trusted
			handler := serverAPI.Router(nil)
			request := httptest.NewRequest("PATCH", fmt.Sprintf("/api/projects/%d", project.ID), strings.NewReader(`{"build_command":"make"}`))
			request.RemoteAddr = test.remote
			request.Header.Set("Authorization", "Bearer "+admin)
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("X-Forwarded-For", test.forwarded)
			request.Header.Set("X-Real-IP", test.real)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != 200 {
				t.Fatal(response.Code, response.Body.String())
			}
			var event storage.AuditEvent
			if err := serverAPI.DB.First(&event).Error; err != nil {
				t.Fatal(err)
			}
			if event.IP != test.want {
				t.Fatalf("audit IP = %q, want %q", event.IP, test.want)
			}
		})
	}
}

func TestTrustedProxyRateLimit(t *testing.T) {
	for _, trusted := range []bool{false, true} {
		t.Run(fmt.Sprintf("trusted=%t", trusted), func(t *testing.T) {
			serverAPI, _, _, _ := fixture(t)
			if trusted {
				serverAPI.Config.Server.TrustedProxies = []string{"127.0.0.1"}
			}
			handler := serverAPI.Router(nil)
			handler.GET("/test-proxy-rate-limit", rateLimit(1), func(requestContext *gin.Context) { requestContext.Status(204) })
			for index, clientIP := range []string{"198.51.100.1", "198.51.100.2", "198.51.100.1"} {
				request := httptest.NewRequest("GET", "/test-proxy-rate-limit", nil)
				request.RemoteAddr = "127.0.0.1:1234"
				request.Header.Set("X-Forwarded-For", clientIP)
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, request)
				want := 204
				if index == 2 || index == 1 && !trusted {
					want = 429
				}
				if response.Code != want {
					t.Fatalf("request %d: status = %d, want %d", index, response.Code, want)
				}
			}
		})
	}
}
