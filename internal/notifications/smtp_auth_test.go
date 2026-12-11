package notifications

import (
	"net/smtp"
	"testing"
)

func TestSMTPPasswordAuthRequiresTLSAndMatchingHost(t *testing.T) {
	for _, mechanism := range []string{"PLAIN", "LOGIN"} {
		for _, server := range []smtp.ServerInfo{
			{Name: "smtp.example", Auth: []string{mechanism}},
			{Name: "localhost", Auth: []string{mechanism}},
			{Name: "other.example", TLS: true, Auth: []string{mechanism}},
		} {
			auth := &smtpPasswordAuth{host: "smtp.example", username: "user", password: "secret"}
			protocol, response, err := auth.Start(&server)
			if err == nil || protocol != "" || len(response) != 0 {
				t.Fatal("unsafe authentication accepted")
			}
		}
	}
}

func TestSMTPLoginExchange(t *testing.T) {
	for _, challenges := range []int{0, 1, 2, 3} {
		auth := &smtpPasswordAuth{host: "smtp.example", username: "user", password: "secret"}
		protocol, response, err := auth.Start(&smtp.ServerInfo{Name: "smtp.example", TLS: true, Auth: []string{"LOGIN"}})
		if err != nil || protocol != "LOGIN" || response != nil {
			t.Fatal("LOGIN start failed")
		}
		for step := 0; step < challenges; step++ {
			response, err = auth.Next([]byte("arbitrary prompt"), true)
			if step >= 2 {
				if err == nil || response != nil {
					t.Fatal("extra challenge accepted")
				}
				break
			}
			expected := "user"
			if step == 1 {
				expected = "secret"
			}
			if err != nil || string(response) != expected {
				t.Fatal("unexpected LOGIN response")
			}
		}
		response, err = auth.Next(nil, false)
		if (err == nil) != (challenges == 2) || response != nil {
			t.Fatal("unexpected LOGIN completion")
		}
	}
}
