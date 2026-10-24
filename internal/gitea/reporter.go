package gitea

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

var commitSHA = regexp.MustCompile(`^[a-fA-F0-9]{40}([a-fA-F0-9]{24})?$`)

// Reporter последовательно доставляет актуальные статусы; сетевые операции никогда не выполняются под блокировками очереди.
type Reporter struct {
	db           *gorm.DB
	settings     config.Gitea
	settingsHash string
	client       *http.Client
	cursor       uint
}

type commitStatus struct {
	State       string `json:"state"`
	Context     string `json:"context"`
	Description string `json:"description"`
	TargetURL   string `json:"target_url"`
}

// New создаёт отправитель с тайм-аутом и запретом любых HTTP redirect, исключая пересылку токена другому адресу.
func New(db *gorm.DB, settings config.Gitea) *Reporter {
	settings.URL = strings.TrimRight(settings.URL, "/")
	settings.BuilderURL = strings.TrimRight(settings.BuilderURL, "/")
	// Здесь только строки и срез строк: Marshal не может вернуть ошибку неподдерживаемого типа.
	configuration, _ := json.Marshal(struct {
		URL, BuilderURL string
		Repositories    []string
	}{settings.URL, settings.BuilderURL, settings.Repositories})
	return &Reporter{
		db: db, settings: settings, settingsHash: digest(string(configuration)),
		client: &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone(), Timeout: 5 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

// digest вычисляет отпечаток настроек без сохранения URL репозитория или токена в таблице доставки.
func digest(value string) string {
	hash := sha256.Sum256([]byte(value))
	return hex.EncodeToString(hash[:])
}

// Run сверяет БД раз в секунду, продолжая повторы после рестарта; отмена прерывает текущий HTTP-запрос.
func (reporter *Reporter) Run(ctx context.Context) {
	if !reporter.settings.Enabled {
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	defer reporter.client.CloseIdleConnections()
	for {
		if err := reporter.sync(ctx); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Gitea status synchronization failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// sync обрабатывает страницу последних заданий для каждого commit/проекта/окружения; промежуточные состояния могут объединяться.
func (reporter *Reporter) sync(ctx context.Context) error {
	latest := reporter.db.Model(&storage.Build{}).Select("MAX(id)").Group("project_id, LOWER(commit_sha), environment")
	var builds []storage.Build
	if err := reporter.db.WithContext(ctx).Preload("Project").Where("id IN (?) AND id > ?", latest, reporter.cursor).Order("id").Limit(100).Find(&builds).Error; err != nil {
		return err
	}
	for _, build := range builds {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		repository, allowed := reporter.settings.Repository(build.Project.RepoURL)
		payload, valid := statusFor(build, reporter.settings.BuilderURL)
		if !allowed || !valid {
			reporter.cursor = build.ID
			continue
		}
		var delivery storage.GiteaDelivery
		if err := reporter.db.WithContext(ctx).Where("build_id = ?", build.ID).Limit(1).Find(&delivery).Error; err != nil {
			return err
		}
		repoHash := digest(build.Project.RepoURL)
		unchanged := delivery.Status == build.Status && delivery.RepoHash == repoHash && delivery.SettingsHash == reporter.settingsHash
		if unchanged && (delivery.Succeeded || delivery.NextAttemptAt.After(time.Now())) {
			reporter.cursor = build.ID
			continue
		}
		// Повтор мог появиться после чтения страницы: старое задание не должно перезаписать его контекст.
		var current storage.Build
		if err := reporter.db.WithContext(ctx).Where("project_id = ? AND LOWER(commit_sha) = ? AND environment = ?", build.ProjectID, strings.ToLower(build.CommitSHA), build.Environment).Order("id DESC").First(&current).Error; err != nil {
			return err
		}
		if current.ID != build.ID || current.Status != build.Status {
			reporter.cursor = build.ID
			continue
		}
		attempts := 1
		if unchanged {
			attempts = min(delivery.Attempts+1, 8)
		}
		statusCode, succeeded := reporter.send(ctx, repository, strings.ToLower(build.CommitSHA), payload)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		delivery = storage.GiteaDelivery{BuildID: build.ID, Status: build.Status, RepoHash: repoHash, SettingsHash: reporter.settingsHash, Succeeded: succeeded, Attempts: attempts, NextAttemptAt: time.Now().UTC().Add(min(5*time.Second*time.Duration(1<<(attempts-1)), 5*time.Minute))}
		if err := reporter.db.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "build_id"}}, UpdateAll: true}).Create(&delivery).Error; err != nil {
			return err
		}
		if !succeeded {
			// Ответ, URL и текст транспортной ошибки могут содержать секреты; журналируем только собственные ID и HTTP-код.
			slog.WarnContext(ctx, "Gitea status delivery failed", "build_id", build.ID, "status_code", statusCode)
		}
		reporter.cursor = build.ID
	}
	if len(builds) < 100 {
		reporter.cursor = 0
	}
	return nil
}

// statusFor строит только фиксированное описание; команды, ошибки и сообщения коммитов не отправляются в Gitea.
func statusFor(build storage.Build, builderURL string) (commitStatus, bool) {
	payload := commitStatus{Context: fmt.Sprintf("gitea-builder/project-%d", build.ProjectID), TargetURL: fmt.Sprintf("%s/builds/%d", builderURL, build.ID)}
	if !commitSHA.MatchString(build.CommitSHA) {
		return payload, false
	}
	if build.Environment != "" {
		if build.Environment != "staging" && build.Environment != "production" {
			return payload, false
		}
		payload.Context += "/" + build.Environment
	}
	switch build.Status {
	case "pending":
		payload.State, payload.Description = "pending", "Queued"
	case "running":
		payload.State, payload.Description = "pending", "Build and deployment running"
	case "cancel_requested":
		payload.State, payload.Description = "pending", "Cancellation requested"
	case "success":
		payload.State, payload.Description = "success", "Build and deployment succeeded"
	case "failed":
		payload.State, payload.Description = "failure", "Build or deployment failed"
	case "cancelled", "skipped":
		payload.State, payload.Description = "error", "Build cancelled or skipped"
	default:
		return payload, false
	}
	return payload, true
}

// send выполняет один POST на доверенный адрес без redirect, отбрасывая тело ответа без журналирования.
func (reporter *Reporter) send(ctx context.Context, repository, sha string, payload commitStatus) (int, bool) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, false
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, reporter.settings.URL+"/api/v1/repos/"+repository+"/statuses/"+sha, bytes.NewReader(body))
	if err != nil {
		return 0, false
	}
	request.Header.Set("Authorization", "token "+reporter.settings.Token)
	request.Header.Set("Content-Type", "application/json")
	response, err := reporter.client.Do(request)
	if err != nil {
		return 0, false
	}
	defer response.Body.Close()
	_, err = io.Copy(io.Discard, io.LimitReader(response.Body, 8192))
	return response.StatusCode, err == nil && response.StatusCode == http.StatusCreated
}
