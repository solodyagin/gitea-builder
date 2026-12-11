package notifications

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"strings"
	"time"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

// sendEmail доставляет безопасный payload через SMTP с проверкой TLS, общим тайм-аутом и отменой соединения.
// Ошибки сервера и credentials не покидают транспорт; общий outbox управляет повторами.
func (worker *Worker) sendEmail(ctx context.Context, channel config.NotificationChannel, delivery storage.NotificationDelivery) (int, string) {
	message, err := emailMessage(worker.settings.SMTP.From, delivery)
	if err != nil {
		return 0, "invalid_payload"
	}
	return worker.sendSMTP(ctx, channel.To, message)
}

// sendSMTP отправляет письмо одному проверенному набору получателей без сохранения ответа сервера.
func (worker *Worker) sendSMTP(ctx context.Context, recipients []string, message []byte) (int, string) {
	settings := worker.settings.SMTP
	host, _, err := net.SplitHostPort(settings.Address)
	if err != nil {
		return 0, "configuration_error"
	}
	attemptContext, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	connection, err := (&net.Dialer{}).DialContext(attemptContext, "tcp", settings.Address)
	if err != nil {
		return 0, "network_error"
	}
	defer connection.Close()
	stop := context.AfterFunc(attemptContext, func() { _ = connection.Close() })
	defer stop()
	deadline, _ := attemptContext.Deadline()
	if err := connection.SetDeadline(deadline); err != nil {
		return 0, "network_error"
	}
	tlsSettings := worker.smtpTLSConfig.Clone()
	tlsSettings.ServerName = host
	var smtpConnection net.Conn = connection
	if settings.TLS == "tls" {
		secured := tls.Client(connection, tlsSettings)
		if err := secured.HandshakeContext(attemptContext); err != nil {
			return 0, "smtp_error"
		}
		smtpConnection = secured
	}
	client, err := smtp.NewClient(smtpConnection, host)
	if err != nil {
		return 0, "smtp_error"
	}
	defer client.Close()
	if settings.TLS == "" || settings.TLS == "starttls" {
		if err := client.StartTLS(tlsSettings); err != nil {
			return 0, "smtp_error"
		}
	}
	if settings.Username != "" {
		if settings.TLS == "none" {
			return 0, "configuration_error"
		}
		if err := client.Auth(&smtpPasswordAuth{host: host, username: settings.Username, password: settings.Password}); err != nil {
			return 0, "smtp_error"
		}
	}
	if err := client.Mail(settings.From); err != nil {
		return 0, "smtp_error"
	}
	for _, recipient := range recipients {
		if err := client.Rcpt(recipient); err != nil {
			return 0, "smtp_error"
		}
	}
	writer, err := client.Data()
	if err != nil {
		return 0, "smtp_error"
	}
	if _, err := writer.Write(message); err != nil {
		return 0, "smtp_error"
	}
	if err := writer.Close(); err != nil {
		return 0, "smtp_error"
	}
	// После подтверждения DATA письмо принято: ошибка QUIT не должна создавать лишний повтор.
	_ = client.Quit()
	return 0, ""
}

// emailMessage формирует текстовое MIME-письмо без логов, имён проектов и адресов других получателей.
func emailMessage(from string, delivery storage.NotificationDelivery, unsubscribe ...string) ([]byte, error) {
	var payload Payload
	if err := json.Unmarshal([]byte(delivery.Payload), &payload); err != nil {
		return nil, err
	}
	// Тема берётся из фиксированного словаря, а не из произвольных полей payload.
	labels := map[string]string{
		"build.failed": "Build failed", "build.recovered": "Build recovered", "build.succeeded": "Build succeeded",
		"release.promoted": "Release promoted", "release.rolled_back": "Release rolled back", "notification.test": "Test notification",
	}
	label, ok := labels[payload.Event]
	if !ok {
		return nil, fmt.Errorf("invalid email event")
	}
	var message bytes.Buffer
	fmt.Fprintf(&message, "From: %s\r\nTo: undisclosed-recipients:;\r\nSubject: [Gitea Builder] %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", from, label, payload.OccurredAt.Format(time.RFC1123Z))
	body := fmt.Sprintf("Gitea Builder: %s\nProject ID: %d\nEnvironment: %s\nStatus: %s\nEvents: %s\nOccurred at: %s\nDelivery ID: %s\n", label, payload.ProjectID, payload.Environment, payload.Status, strings.Join(payload.Events, ", "), payload.OccurredAt.Format(time.RFC3339), payload.DeliveryID)
	if payload.BuildID != nil {
		body += fmt.Sprintf("Build ID: %d\n", *payload.BuildID)
	}
	if payload.CommitSHA != "" {
		body += "Commit: " + payload.CommitSHA + "\n"
	}
	if payload.BuildURL != "" {
		body += "Build URL: " + payload.BuildURL + "\n"
	}
	if len(unsubscribe) > 0 {
		body += "Unsubscribe / Отписаться: " + unsubscribe[0] + "\n"
	}
	writer := quotedprintable.NewWriter(&message)
	if _, err := writer.Write([]byte(body)); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return message.Bytes(), nil
}

// SendVerification отправляет ссылку подтверждения; токен находится во фрагменте и не попадает в HTTP-журнал.
func (worker *Worker) SendVerification(ctx context.Context, email, token string) error {
	if !worker.settings.EmailEnabled() {
		return fmt.Errorf("personal email unavailable")
	}
	var message bytes.Buffer
	fmt.Fprintf(&message, "From: %s\r\nTo: undisclosed-recipients:;\r\nSubject: [Gitea Builder] Confirm email\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", worker.settings.SMTP.From)
	writer := quotedprintable.NewWriter(&message)
	link := strings.TrimRight(worker.settings.BuilderURL, "/") + "/email/confirm#token=" + token
	if _, err := writer.Write([]byte("Подтвердите email для уведомлений Gitea Builder. Ссылка действует 24 часа.\n" + link + "\nЕсли вы не запрашивали письмо, проигнорируйте его.\n")); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	_, reason := worker.sendSMTP(ctx, []string{email}, message.Bytes())
	if reason != "" {
		return fmt.Errorf("email delivery unavailable")
	}
	return nil
}

// sendPersonal разрешает адрес непосредственно перед SMTP и добавляет ссылку с правом только на отписку.
func (worker *Worker) sendPersonal(ctx context.Context, delivery storage.NotificationDelivery) (int, string) {
	var profile storage.NotificationProfile
	if err := worker.db.WithContext(ctx).First(&profile, "user_id = ?", delivery.RecipientID).Error; err != nil {
		return 0, "subscription_unavailable"
	}
	if profile.EmailVersion != delivery.EmailVersion {
		return 0, "subscription_unavailable"
	}
	token, err := UnsubscribeToken(worker.tokenKey, delivery.RecipientID, delivery.ProjectID, delivery.EmailVersion)
	if err != nil {
		return 0, "configuration_error"
	}
	message, err := emailMessage(worker.settings.SMTP.From, delivery, strings.TrimRight(worker.settings.BuilderURL, "/")+"/email/unsubscribe#token="+token)
	if err != nil {
		return 0, "invalid_payload"
	}
	return worker.sendSMTP(ctx, []string{profile.Email}, message)
}
