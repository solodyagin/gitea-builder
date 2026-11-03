package config

import (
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

func TestZitadelUnknownFieldsAreIgnored(t *testing.T) {
	for _, document := range []string{
		"zitadel:\n  enabled: true\n  issuer: https://identity.example\n  client_id: client\n  unknown_option: {value: true}\n",
		"defaults: &defaults\n  unknown_option: null\nzitadel:\n  <<: *defaults\n  enabled: true\n  issuer: https://identity.example\n  client_id: client\n",
	} {
		var settings struct {
			Zitadel Zitadel `yaml:"zitadel"`
		}
		if err := yaml.Unmarshal([]byte(document), &settings); err != nil {
			t.Fatal(err)
		}
		if settings.Zitadel != (Zitadel{Enabled: true, Issuer: "https://identity.example", ClientID: "client"}) {
			t.Fatal(settings.Zitadel)
		}
	}
}
