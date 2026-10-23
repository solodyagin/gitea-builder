package config

import "testing"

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
