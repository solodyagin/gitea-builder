package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoadTrustedProxies(t *testing.T) {
	t.Setenv("SECRET_KEY", strings.Repeat("01", 32))
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("DATABASE_PASSWORD_FILE", "")
	for _, test := range []struct {
		name    string
		yaml    string
		want    []string
		invalid bool
	}{
		{name: "default", yaml: "{}"},
		{name: "empty", yaml: "server:\n  trusted_proxies: []", want: []string{}},
		{name: "addresses and networks", yaml: "server:\n  trusted_proxies: ['127.0.0.1', '::1', '10.0.0.0/24', '2001:db8::/32']", want: []string{"127.0.0.1", "::1", "10.0.0.0/24", "2001:db8::/32"}},
		{name: "hostname", yaml: "server:\n  trusted_proxies: ['localhost']", invalid: true},
		{name: "invalid IP", yaml: "server:\n  trusted_proxies: ['999.0.0.1']", invalid: true},
		{name: "invalid CIDR", yaml: "server:\n  trusted_proxies: ['127.0.0.1', '10.0.0.0/33']", invalid: true},
		{name: "port", yaml: "server:\n  trusted_proxies: ['127.0.0.1:8080']", invalid: true},
		{name: "blank", yaml: "server:\n  trusted_proxies: ['']", invalid: true},
		{name: "scalar", yaml: "server:\n  trusted_proxies: '127.0.0.1'", invalid: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			filename := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(filename, []byte(test.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			settings, err := Load(filename)
			if test.invalid {
				if err == nil || !strings.Contains(err.Error(), "trusted_proxies") && test.name != "scalar" {
					t.Fatalf("expected proxy configuration error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(settings.Server.TrustedProxies, test.want) {
				t.Fatalf("trusted proxies = %v, want %v", settings.Server.TrustedProxies, test.want)
			}
		})
	}
}
