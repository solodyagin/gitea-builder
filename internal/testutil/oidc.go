package testutil

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type OIDCServer struct {
	*httptest.Server
	Roles            any
	ExpectedScope    string
	Username         string
	Subject          string
	Audience         string
	TokenIssuer      string
	TokenError       string
	Expired          bool
	InvalidSignature bool
	Polls            atomic.Int32
}

// OIDC создаёт изолированный OIDC-провайдер с настоящей подписью JWT и управляемыми ответами Device Flow.
func OIDC(t testing.TB) *OIDCServer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	provider := &OIDCServer{Subject: "zitadel-user-123", Audience: "device-client", Username: "external-user", Roles: map[string]any{"viewer": map[string]string{"org-1": "example.com"}}}
	provider.Server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/.well-known/openid-configuration":
			json.NewEncoder(writer).Encode(map[string]any{"issuer": provider.URL, "device_authorization_endpoint": provider.URL + "/device", "token_endpoint": provider.URL + "/token", "jwks_uri": provider.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			json.NewEncoder(writer).Encode(map[string]any{"keys": []any{map[string]any{"kty": "RSA", "kid": "test-key", "alg": "RS256", "use": "sig", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
		case "/device":
			request.ParseForm()
			if request.Form.Get("client_id") != "device-client" || (!strings.HasPrefix(request.Form.Get("scope"), "openid profile") || provider.ExpectedScope != "" && request.Form.Get("scope") != provider.ExpectedScope) {
				writer.WriteHeader(400)
				return
			}
			json.NewEncoder(writer).Encode(map[string]any{"device_code": "never-expose-this-secret", "user_code": "TEST-CODE", "verification_uri": provider.URL + "/verify", "verification_uri_complete": provider.URL + "/verify?user_code=TEST-CODE", "expires_in": 30, "interval": 5})
		case "/token":
			provider.Polls.Add(1)
			request.ParseForm()
			if request.Form.Get("device_code") != "never-expose-this-secret" || request.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:device_code" {
				writer.WriteHeader(400)
				return
			}
			if provider.TokenError != "" {
				writer.WriteHeader(400)
				json.NewEncoder(writer).Encode(map[string]string{"error": provider.TokenError, "error_description": "do-not-expose-this-provider-secret"})
				return
			}
			issuer := provider.URL
			if provider.TokenIssuer != "" {
				issuer = provider.TokenIssuer
			}
			expiry := time.Now().Add(time.Minute)
			if provider.Expired {
				expiry = time.Now().Add(-time.Minute)
			}
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"urn:zitadel:iam:org:project:other-project:roles": map[string]any{"admin": map[string]string{"org": "example.com"}}, "preferred_username": provider.Username, "urn:zitadel:iam:org:project:roles": provider.Roles, "iss": issuer, "sub": provider.Subject, "aud": provider.Audience, "exp": expiry.Unix(), "iat": time.Now().Add(-2 * time.Minute).Unix()})
			token.Header["kid"] = "test-key"
			signed, err := token.SignedString(key)
			if err != nil {
				writer.WriteHeader(500)
				return
			}
			if provider.InvalidSignature {
				signed = signed[:len(signed)-10] + "aaaaaaaaaa"
			}
			json.NewEncoder(writer).Encode(map[string]string{"id_token": signed, "access_token": "provider-access-token", "token_type": "Bearer"})
		default:
			writer.WriteHeader(404)
		}
	}))
	t.Cleanup(provider.Close)
	return provider
}
