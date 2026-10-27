package notifications

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

type smtpReceipt struct {
	commands []string
	message  string
}

func smtpFixture(t *testing.T, reject bool) (string, <-chan smtpReceipt) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	receipts := make(chan smtpReceipt, 16)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			_ = connection.SetDeadline(time.Now().Add(3 * time.Second))
			reader := textproto.NewReader(bufio.NewReader(connection))
			_, _ = io.WriteString(connection, "220 fixture ESMTP\r\n")
			receipt := smtpReceipt{}
			for {
				line, err := reader.ReadLine()
				if err != nil {
					break
				}
				receipt.commands = append(receipt.commands, line)
				if line == "DATA" {
					if reject {
						_, _ = io.WriteString(connection, "550 fixture-private-response\r\n")
						break
					}
					_, _ = io.WriteString(connection, "354 send message\r\n")
					data, _ := reader.ReadDotBytes()
					receipt.message = string(data)
					_, _ = io.WriteString(connection, "250 accepted\r\n")
				} else if line == "QUIT" {
					_, _ = io.WriteString(connection, "221 bye\r\n")
					break
				} else {
					_, _ = io.WriteString(connection, "250 fixture\r\n")
				}
			}
			_ = connection.Close()
			receipts <- receipt
		}
	}()
	t.Cleanup(func() { _ = listener.Close(); <-done })
	return listener.Addr().String(), receipts
}

func TestEmailOutboxAndMessage(t *testing.T) {
	address, receipts := smtpFixture(t, false)
	worker, project := setupWorker(t, nil)
	channel := config.NotificationChannel{Name: "operations", Type: "email", To: []string{"first@example.com", "second@example.com"}, AllowPersonalProjects: true}
	worker.settings.Channels = []config.NotificationChannel{channel}
	worker.settings.SMTP = config.NotificationSMTP{Address: address, TLS: "none", From: "builder@example.com"}
	addRule(t, worker.db, project, "", "build.failed")
	addEvent(t, worker.db, project, "failed", "", false, false)
	discover(t, worker)
	deliver(t, worker)
	receipt := <-receipts
	for _, command := range []string{"MAIL FROM:<builder@example.com>", "RCPT TO:<first@example.com>", "RCPT TO:<second@example.com>", "DATA"} {
		if !strings.Contains(strings.Join(receipt.commands, "\n"), command) {
			t.Fatal("missing SMTP command", command)
		}
	}
	message, err := mail.ReadMessage(strings.NewReader(receipt.message))
	if err != nil {
		t.Fatal(err)
	}
	if message.Header.Get("Subject") != "[Gitea Builder] Build failed" || message.Header.Get("Content-Type") != "text/plain; charset=UTF-8" {
		t.Fatal("invalid MIME headers")
	}
	for _, expected := range []string{"build.failed", "Build URL: https://builder.example/builds/", "Delivery ID:"} {
		if !strings.Contains(receipt.message, expected) {
			t.Fatal("missing message field", expected)
		}
	}
	for _, secret := range []string{"secret-message", "secret-error", "first@example.com", "second@example.com", project.RepoURL} {
		if strings.Contains(receipt.message, secret) {
			t.Fatal("email exposed private data")
		}
	}
	var delivery storage.NotificationDelivery
	if err := worker.db.Preload("Attempts").First(&delivery).Error; err != nil || delivery.Status != "delivered" || len(delivery.Attempts) != 1 || delivery.Attempts[0].StatusCode != 0 {
		t.Fatal("email not delivered", err)
	}
	// Перестановка получателей сохраняет назначение, смена набора отменяет старую доставку.
	reordered := channel
	reordered.To = []string{"second@example.com", "first@example.com"}
	if EndpointHash(channel) != EndpointHash(reordered) {
		t.Fatal("recipient order changed endpoint")
	}
	addEvent(t, worker.db, project, "failed", "", false, false)
	discover(t, worker)
	worker.settings.Channels[0].To = []string{"other@example.com"}
	deliver(t, worker)
	var cancelled int64
	worker.db.Model(&storage.NotificationDelivery{}).Where("status = ?", "cancelled").Count(&cancelled)
	if cancelled != 1 {
		t.Fatal("old email sent to new recipients")
	}
}

func TestEmailRetryAndMandatoryTLS(t *testing.T) {
	for _, mode := range []string{"none", "starttls", "tls"} {
		t.Run(mode, func(t *testing.T) {
			address, receipts := smtpFixture(t, true)
			worker, project := setupWorker(t, nil)
			channel := config.NotificationChannel{Name: "operations", Type: "email", To: []string{"recipient@example.com"}, AllowPersonalProjects: true}
			worker.settings.Channels = []config.NotificationChannel{channel}
			worker.settings.SMTP = config.NotificationSMTP{Address: address, TLS: mode, From: "builder@example.com"}
			delivery, err := NewDelivery(Payload{ProjectID: project.ID, Event: "notification.test", Status: "test", OccurredAt: time.Now()}, channel)
			if err != nil {
				t.Fatal(err)
			}
			if err := worker.db.Create(&delivery).Error; err != nil {
				t.Fatal(err)
			}
			deliver(t, worker)
			receipt := <-receipts
			if mode != "none" && strings.Contains(strings.Join(receipt.commands, "\n"), "MAIL FROM") {
				t.Fatal("TLS downgraded to plaintext")
			}
			var stored storage.NotificationDelivery
			if err := worker.db.Preload("Attempts").First(&stored).Error; err != nil || stored.Status != "pending" || stored.ErrorKind != "smtp_error" || stored.AttemptCount != 1 || !stored.NextAttemptAt.After(time.Now()) {
				t.Fatal("SMTP failure lost retry", err)
			}
			encoded := stored.ErrorKind
			if strings.Contains(encoded, "fixture-private-response") {
				t.Fatal("SMTP response persisted")
			}
		})
	}
}

func TestEmailCancellationClosesConnection(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	started, closed := make(chan struct{}), make(chan struct{})
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		defer connection.Close()
		_ = connection.SetDeadline(time.Now().Add(3 * time.Second))
		close(started)
		_, _ = io.Copy(io.Discard, connection)
		close(closed)
	}()
	worker := New(nil, config.Notifications{SMTP: config.NotificationSMTP{Address: listener.Addr().String(), TLS: "none", From: "builder@example.com"}})
	defer worker.client.CloseIdleConnections()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		_, _ = worker.sendEmail(ctx, config.NotificationChannel{To: []string{"recipient@example.com"}}, storage.NotificationDelivery{Payload: `{"event":"notification.test"}`})
		close(done)
	}()
	<-started
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("SMTP did not cancel")
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("SMTP connection leaked")
	}
}

func TestEmailTLSAndAuthentication(t *testing.T) {
	certificateServer := httptest.NewTLSServer(http.NotFoundHandler())
	defer certificateServer.Close()
	roots := x509.NewCertPool()
	roots.AddCert(certificateServer.Certificate())
	for _, mode := range []string{"starttls", "tls"} {
		for _, trusted := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/trusted=%t", mode, trusted), func(t *testing.T) {
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer listener.Close()
				received := make(chan smtpReceipt, 1)
				go func() {
					connection, err := listener.Accept()
					if err != nil {
						return
					}
					defer connection.Close()
					_ = connection.SetDeadline(time.Now().Add(3 * time.Second))
					secure := false
					serverTLS := certificateServer.TLS.Clone()
					if mode == "tls" {
						secured := tls.Server(connection, serverTLS)
						if err := secured.Handshake(); err != nil {
							received <- smtpReceipt{}
							return
						}
						connection = secured
						secure = true
					}
					reader := textproto.NewReader(bufio.NewReader(connection))
					_, _ = io.WriteString(connection, "220 fixture ESMTP\r\n")
					receipt := smtpReceipt{}
					defer func() { received <- receipt }()
					for {
						line, err := reader.ReadLine()
						if err != nil {
							return
						}
						receipt.commands = append(receipt.commands, line)
						switch {
						case strings.HasPrefix(line, "EHLO"):
							_, _ = io.WriteString(connection, "250-fixture\r\n250-STARTTLS\r\n250 AUTH PLAIN\r\n")
						case line == "STARTTLS":
							_, _ = io.WriteString(connection, "220 begin TLS\r\n")
							secured := tls.Server(connection, serverTLS)
							if err := secured.Handshake(); err != nil {
								return
							}
							connection = secured
							reader = textproto.NewReader(bufio.NewReader(connection))
							secure = true
						case strings.HasPrefix(line, "AUTH PLAIN "):
							expected := base64.StdEncoding.EncodeToString([]byte("\x00builder\x00smtp-password"))
							if !secure || strings.TrimPrefix(line, "AUTH PLAIN ") != expected {
								t.Error("invalid or unprotected SMTP authentication")
								return
							}
							_, _ = io.WriteString(connection, "235 authenticated\r\n")
						case line == "DATA":
							_, _ = io.WriteString(connection, "354 send message\r\n")
							data, _ := reader.ReadDotBytes()
							receipt.message = string(data)
							_, _ = io.WriteString(connection, "250 accepted\r\n")
						case line == "QUIT":
							_, _ = io.WriteString(connection, "221 bye\r\n")
							return
						default:
							_, _ = io.WriteString(connection, "250 OK\r\n")
						}
					}
				}()
				worker := New(nil, config.Notifications{SMTP: config.NotificationSMTP{Address: listener.Addr().String(), TLS: mode, From: "builder@example.com", Username: "builder", Password: "smtp-password"}})
				defer worker.client.CloseIdleConnections()
				if trusted {
					worker.smtpTLSConfig.RootCAs = roots
				}
				_, kind := worker.sendEmail(context.Background(), config.NotificationChannel{To: []string{"recipient@example.com"}}, storage.NotificationDelivery{Payload: `{"event":"notification.test"}`})
				receipt := <-received
				if trusted {
					if kind != "" || receipt.message == "" || !strings.Contains(strings.Join(receipt.commands, "\n"), "AUTH PLAIN ") {
						t.Fatal("secure authenticated delivery failed", kind)
					}
				} else if kind != "smtp_error" || receipt.message != "" || strings.Contains(strings.Join(receipt.commands, "\n"), "AUTH PLAIN ") {
					t.Fatal("untrusted certificate accepted or credentials exposed", kind)
				}
			})
		}
	}
}
