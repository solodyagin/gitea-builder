package config

import (
	"fmt"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestZitadelConfiguration(t *testing.T) {
	for _, test := range []struct {
		issuer, client string
		valid          bool
	}{
		{"https://identity.example", "client", true},
		{"http://127.0.0.1:9000", "client", true},
		{"http://identity.example", "client", false},
		{"https://identity.example/", "client", false},
		{"https://identity.example?issuer=another", "client", false},
		{"https://user:password@identity.example", "client", false},
		{"https://identity.example", "", false},
	} {
		if err := (Zitadel{Enabled: true, Issuer: test.issuer, ClientID: test.client}).Validate(); (err == nil) != test.valid {
			t.Errorf("%s: %v", test.issuer, err)
		}
	}
}

func TestZitadelRoleMappingIsRejected(t *testing.T) {
	for _, value := range []string{"null", "{}", "{secret-role: {role: admin}}"} {
		for _, enabled := range []bool{true, false} {
			var settings Zitadel
			err := yaml.Unmarshal([]byte(fmt.Sprintf("enabled: %t\nrole_mapping: %s\n", enabled, value)), &settings)
			if err == nil || !strings.Contains(err.Error(), "role_mapping was removed") || strings.Contains(err.Error(), "secret-role") {
				t.Fatal(err)
			}
		}
	}
}

func TestZitadelMergedRoleMappingIsRejected(t *testing.T) {
	var settings struct {
		Zitadel Zitadel `yaml:"zitadel"`
	}
	err := yaml.Unmarshal([]byte("defaults: &defaults\n  role_mapping: null\nzitadel:\n  <<: *defaults\n  enabled: false\n"), &settings)
	if err == nil || !strings.Contains(err.Error(), "role_mapping was removed") {
		t.Fatal(err)
	}
}
