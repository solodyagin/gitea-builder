package deployer

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"gitea-builder/internal/storage"
)

// CheckHealth ожидает последовательных успешных HTTP-ответов с общим таймаутом и без редиректов.
// Запрос выполняется сервером Builder; тело ответа и адрес не попадают в ошибки или журналы.
func CheckHealth(ctx context.Context, check *storage.HealthCheck) error {
	if check == nil {
		return ctx.Err()
	}
	if err := storage.ValidateHealthCheck(check); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(check.TimeoutSeconds)*time.Second)
	defer cancel()
	transport := &http.Transport{DisableKeepAlives: true, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 5 * time.Second}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	successes := 0
	for {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, check.URL, nil)
		if err != nil {
			return errors.New("invalid health check request")
		}
		response, err := client.Do(request)
		if err == nil {
			if response.StatusCode == check.ExpectedStatus {
				successes++
			} else {
				successes = 0
			}
			io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
			response.Body.Close()
		} else {
			successes = 0
		}
		if successes >= check.Successes {
			return ctx.Err()
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return errors.New("application health check failed or cancelled")
		case <-timer.C:
		}
	}
}
