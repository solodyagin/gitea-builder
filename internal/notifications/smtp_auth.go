package notifications

import (
	"fmt"
	"net/smtp"
	"strings"
)

type smtpPasswordAuth struct {
	host, username, password string
	plain                    smtp.Auth
	step                     int
}

// Start выбирает объявленный сервером PLAIN или LOGIN только после TLS и проверки имени сервера.
func (auth *smtpPasswordAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS || server.Name != auth.host {
		return "", nil, fmt.Errorf("SMTP authentication requires TLS and matching server name")
	}
	login := false
	for _, mechanism := range server.Auth {
		switch strings.ToUpper(mechanism) {
		case "PLAIN":
			auth.plain = smtp.PlainAuth("", auth.username, auth.password, auth.host)
			return auth.plain.Start(server)
		case "LOGIN":
			login = true
		}
	}
	if login {
		return "LOGIN", nil, nil
	}
	return "", nil, fmt.Errorf("no supported SMTP authentication mechanism")
}

// Next отвечает на два запроса LOGIN по порядку, не полагаясь на текст подсказок сервера.
func (auth *smtpPasswordAuth) Next(challenge []byte, more bool) ([]byte, error) {
	if auth.plain != nil {
		return auth.plain.Next(challenge, more)
	}
	if !more {
		if auth.step != 2 {
			return nil, fmt.Errorf("incomplete SMTP LOGIN exchange")
		}
		return nil, nil
	}
	auth.step++
	switch auth.step {
	case 1:
		return []byte(auth.username), nil
	case 2:
		return []byte(auth.password), nil
	default:
		return nil, fmt.Errorf("unexpected SMTP LOGIN challenge")
	}
}
