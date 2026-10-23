package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"gitea-builder/internal/auth"
	"gitea-builder/internal/builder"
	"gitea-builder/internal/storage"
)

type Hub struct {
	mu   sync.Mutex
	subs map[chan uint]struct{}
}

// NewHub создаёт реестр подписчиков на изменения сборок.
func NewHub() *Hub { return &Hub{subs: map[chan uint]struct{}{}} }

// Publish уведомляет подписчиков, пропуская сообщения при переполнении их буферов.
func (hub *Hub) Publish(id uint) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for ch := range hub.subs {
		select {
		case ch <- id:
		default:
		}
	}
}

// subscribe регистрирует подписчика и возвращает функцию отписки.
func (hub *Hub) subscribe() (chan uint, func()) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	ch := make(chan uint, 16)
	hub.subs[ch] = struct{}{}
	return ch, func() { hub.mu.Lock(); delete(hub.subs, ch); hub.mu.Unlock() }
}

// buildStream передаёт WebSocket-уведомления о видимых сборках, пока сессия действительна.
func (serverAPI *API) buildStream(requestContext *gin.Context) {
	upgrader := websocket.Upgrader{CheckOrigin: func(request *http.Request) bool { return serverAPI.allowedOrigin(requestContext) }}
	conn, err := upgrader.Upgrade(requestContext.Writer, requestContext.Request, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	ch, unsubscribe := serverAPI.Hub.subscribe()
	defer unsubscribe()
	done := make(chan struct{})
	conn.SetReadLimit(1024)
	conn.SetReadDeadline(time.Now().Add(45 * time.Second))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(45 * time.Second)) })
	go func() {
		defer close(done)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	pingTicker := time.NewTicker(15 * time.Second)
	defer pingTicker.Stop()
	claims := requestContext.MustGet("claims").(*auth.Claims)
	for {
		select {
		case <-done:
			return
		case <-requestContext.Request.Context().Done():
			return
		case id := <-ch:
			if !serverAPI.sessionValid(claims) {
				return
			}
			var count int64
			if err := serverAPI.visibleBuilds(currentUser(requestContext)).Model(&storage.Build{}).Where("id = ?", id).Count(&count).Error; err != nil || count == 0 {
				continue
			}
			conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if conn.WriteJSON(gin.H{"type": "invalidate", "build_id": id}) != nil {
				return
			}
		case <-pingTicker.C:
			if !serverAPI.sessionValid(claims) {
				return
			}
			if conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)) != nil {
				return
			}
		}
	}
}

// sessionValid проверяет срок access-токена и отсутствие отзыва сессии.
func (serverAPI *API) sessionValid(claims *auth.Claims) bool {
	if time.Now().After(claims.ExpiresAt.Time) {
		return false
	}
	var sessionCount int64
	return serverAPI.DB.Model(&storage.Session{}).Where("id = ? AND revoked = ?", claims.SessionID, false).Count(&sessionCount).Error == nil && sessionCount == 1
}

// step загружает шаг после проверки принадлежности сборке и доступа пользователя.
func (serverAPI *API) step(requestContext *gin.Context) (storage.Step, bool) {
	var step storage.Step
	buildID, ok := id(requestContext, "id")
	if !ok {
		return step, false
	}
	if _, allowed := serverAPI.accessibleBuild(requestContext, buildID); !allowed {
		return step, false
	}
	stepID, ok := id(requestContext, "step_id")
	if !ok {
		return step, false
	}
	if err := serverAPI.DB.Where("id = ? AND build_id = ?", stepID, buildID).First(&step).Error; err != nil {
		dbError(requestContext, err)
		return step, false
	}
	return step, true
}

// cursor читает смещение журнала, отдавая приоритет заголовку Last-Event-ID.
func cursor(requestContext *gin.Context) (int64, bool) {
	raw := requestContext.Query("cursor")
	if cursorValue := requestContext.GetHeader("Last-Event-ID"); cursorValue != "" {
		raw = cursorValue
	}
	if raw == "" {
		return 0, true
	}
	cursorValue, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || cursorValue < 0 || cursorValue > builder.MaxLogSize {
		fail(requestContext, 400, "invalid log cursor")
		return 0, false
	}
	return cursorValue, true
}

// readLines читает полные JSONL-строки и возвращает смещение после последней строки.
func readLines(logPath string, offset int64, limit int) ([]builder.LogLine, int64, error) {
	lines := []builder.LogLine{}
	if logPath == "" {
		return lines, offset, nil
	}
	logFile, err := os.Open(logPath)
	if os.IsNotExist(err) {
		return lines, offset, nil
	}
	if err != nil {
		return nil, offset, err
	}
	defer logFile.Close()
	if _, err = logFile.Seek(offset, io.SeekStart); err != nil {
		return nil, offset, err
	}
	reader := bufio.NewReader(logFile)
	for len(lines) < limit {
		encodedLine, err := reader.ReadBytes('\n')
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, offset, err
		}
		offset += int64(len(encodedLine))
		var logLine builder.LogLine
		if err = json.Unmarshal(encodedLine, &logLine); err != nil {
			return nil, offset, err
		}
		logLine.Cursor = offset
		lines = append(lines, logLine)
	}
	return lines, offset, nil
}

// logs возвращает порцию журнала или файл; удалённые по политике хранения логи дают HTTP 410.
func (serverAPI *API) logs(requestContext *gin.Context) {
	step, ok := serverAPI.step(requestContext)
	if !ok {
		return
	}
	if step.LogExpiredAt != nil {
		fail(requestContext, 410, "logs expired under retention policy")
		return
	}
	offset, ok := cursor(requestContext)
	if !ok {
		return
	}
	if requestContext.Query("download") == "1" {
		if step.LogFilePath == "" {
			requestContext.Data(200, "text/plain", nil)
			return
		}
		requestContext.FileAttachment(step.LogFilePath, fmt.Sprintf("build-%d-%s.jsonl", step.BuildID, step.Name))
		return
	}
	lines, next, err := readLines(step.LogFilePath, offset, parseLimit(requestContext, 500, 2000))
	if err != nil {
		fail(requestContext, 500, "unable to read logs")
		return
	}
	requestContext.JSON(200, gin.H{"items": lines, "next_cursor": next, "done": storage.Terminal(step.Status), "truncated": step.Truncated})
}

// logStream передаёт SSE с проверкой сессии и лимитом подключений, завершая поток при удалении логов.
func (serverAPI *API) logStream(requestContext *gin.Context) {
	step, ok := serverAPI.step(requestContext)
	if !ok {
		return
	}
	if step.LogExpiredAt != nil {
		fail(requestContext, 410, "logs expired under retention policy")
		return
	}
	offset, ok := cursor(requestContext)
	if !ok {
		return
	}
	streamEntry, _ := serverAPI.streams.LoadOrStore(step.BuildID, &atomic.Int32{})
	counter := streamEntry.(*atomic.Int32)
	if counter.Add(1) > 10 {
		counter.Add(-1)
		fail(requestContext, 429, "at most 10 log streams per build")
		return
	}
	defer counter.Add(-1)
	requestContext.Header("Content-Type", "text/event-stream")
	requestContext.Header("Cache-Control", "no-cache")
	requestContext.Header("X-Accel-Buffering", "no")
	requestContext.Writer.Flush()
	pollTicker := time.NewTicker(150 * time.Millisecond)
	defer pollTicker.Stop()
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	claims := requestContext.MustGet("claims").(*auth.Claims)
	truncated := false
	for {
		if !serverAPI.sessionValid(claims) {
			return
		}
		if err := serverAPI.DB.First(&step, step.ID).Error; err != nil {
			return
		}
		if step.LogExpiredAt != nil {
			requestContext.SSEvent("retention", gin.H{"error": "logs expired under retention policy"})
			requestContext.Writer.Flush()
			return
		}
		lines, next, err := readLines(step.LogFilePath, offset, 2000)
		if err != nil {
			return
		}
		for _, logLine := range lines {
			encodedLine, _ := json.Marshal(logLine)
			fmt.Fprintf(requestContext.Writer, "id: %d\n", logLine.Cursor)
			if _, err = fmt.Fprintf(requestContext.Writer, "data: %s\n\n", encodedLine); err != nil {
				return
			}
		}
		offset = next
		if step.Truncated && !truncated {
			fmt.Fprint(requestContext.Writer, "event: truncated\ndata: {}\n\n")
			truncated = true
		}
		if storage.Terminal(step.Status) && len(lines) < 2000 {
			fmt.Fprint(requestContext.Writer, "event: done\ndata: {}\n\n")
			requestContext.Writer.Flush()
			return
		}
		requestContext.Writer.Flush()
		select {
		case <-requestContext.Request.Context().Done():
			return
		case <-pollTicker.C:
		case <-ping.C:
			if !serverAPI.sessionValid(claims) {
				fmt.Fprint(requestContext.Writer, "event: expired\ndata: {}\n\n")
				requestContext.Writer.Flush()
				return
			}
			fmt.Fprint(requestContext.Writer, ": ping\n\n")
			requestContext.Writer.Flush()
		}
	}
}
