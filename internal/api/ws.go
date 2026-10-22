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

func NewHub() *Hub { return &Hub{subs: map[chan uint]struct{}{}} }
func (h *Hub) Publish(id uint) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- id:
		default:
		}
	}
}

func (h *Hub) subscribe() (chan uint, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ch := make(chan uint, 16)
	h.subs[ch] = struct{}{}
	return ch, func() { h.mu.Lock(); delete(h.subs, ch); h.mu.Unlock() }
}

func (a *API) buildStream(c *gin.Context) {
	up := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return a.allowedOrigin(c) }}
	conn, e := up.Upgrade(c.Writer, c.Request, nil)
	if e != nil {
		return
	}
	defer conn.Close()
	ch, unsub := a.Hub.subscribe()
	defer unsub()
	done := make(chan struct{})
	conn.SetReadLimit(1024)
	conn.SetReadDeadline(time.Now().Add(45 * time.Second))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(45 * time.Second)) })
	go func() {
		defer close(done)
		for {
			if _, _, e := conn.ReadMessage(); e != nil {
				return
			}
		}
	}()
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	cl := c.MustGet("claims").(*auth.Claims)
	for {
		select {
		case <-done:
			return
		case <-c.Request.Context().Done():
			return
		case id := <-ch:
			if !a.sessionValid(cl) {
				return
			}
			var count int64
			if err := a.visibleBuilds(currentUser(c)).Model(&storage.Build{}).Where("id = ?", id).Count(&count).Error; err != nil || count == 0 {
				continue
			}
			conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if conn.WriteJSON(gin.H{"type": "invalidate", "build_id": id}) != nil {
				return
			}
		case <-t.C:
			if !a.sessionValid(cl) {
				return
			}
			if conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)) != nil {
				return
			}
		}
	}
}

func (a *API) sessionValid(cl *auth.Claims) bool {
	if time.Now().After(cl.ExpiresAt.Time) {
		return false
	}
	var n int64
	return a.DB.Model(&storage.Session{}).Where("id = ? AND revoked = ?", cl.SessionID, false).Count(&n).Error == nil && n == 1
}

func (a *API) step(c *gin.Context) (storage.Step, bool) {
	var s storage.Step
	bid, ok := id(c, "id")
	if !ok {
		return s, false
	}
	if _, allowed := a.accessibleBuild(c, bid); !allowed {
		return s, false
	}
	sid, ok := id(c, "step_id")
	if !ok {
		return s, false
	}
	if e := a.DB.Where("id = ? AND build_id = ?", sid, bid).First(&s).Error; e != nil {
		dbError(c, e)
		return s, false
	}
	return s, true
}

func cursor(c *gin.Context) (int64, bool) {
	raw := c.Query("cursor")
	if v := c.GetHeader("Last-Event-ID"); v != "" {
		raw = v
	}
	if raw == "" {
		return 0, true
	}
	v, e := strconv.ParseInt(raw, 10, 64)
	if e != nil || v < 0 || v > builder.MaxLogSize {
		fail(c, 400, "invalid log cursor")
		return 0, false
	}
	return v, true
}

func readLines(p string, offset int64, limit int) ([]builder.LogLine, int64, error) {
	lines := []builder.LogLine{}
	if p == "" {
		return lines, offset, nil
	}
	f, e := os.Open(p)
	if os.IsNotExist(e) {
		return lines, offset, nil
	}
	if e != nil {
		return nil, offset, e
	}
	defer f.Close()
	if _, e = f.Seek(offset, io.SeekStart); e != nil {
		return nil, offset, e
	}
	r := bufio.NewReader(f)
	for len(lines) < limit {
		b, e := r.ReadBytes('\n')
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, offset, e
		}
		offset += int64(len(b))
		var l builder.LogLine
		if e = json.Unmarshal(b, &l); e != nil {
			return nil, offset, e
		}
		l.Cursor = offset
		lines = append(lines, l)
	}
	return lines, offset, nil
}

func (a *API) logs(c *gin.Context) {
	s, ok := a.step(c)
	if !ok {
		return
	}
	off, ok := cursor(c)
	if !ok {
		return
	}
	if c.Query("download") == "1" {
		if s.LogFilePath == "" {
			c.Data(200, "text/plain", nil)
			return
		}
		c.FileAttachment(s.LogFilePath, fmt.Sprintf("build-%d-%s.jsonl", s.BuildID, s.Name))
		return
	}
	lines, next, e := readLines(s.LogFilePath, off, parseLimit(c, 500, 2000))
	if e != nil {
		fail(c, 500, "unable to read logs")
		return
	}
	c.JSON(200, gin.H{"items": lines, "next_cursor": next, "done": storage.Terminal(s.Status), "truncated": s.Truncated})
}

func (a *API) logStream(c *gin.Context) {
	s, ok := a.step(c)
	if !ok {
		return
	}
	off, ok := cursor(c)
	if !ok {
		return
	}
	v, _ := a.streams.LoadOrStore(s.BuildID, &atomic.Int32{})
	counter := v.(*atomic.Int32)
	if counter.Add(1) > 10 {
		counter.Add(-1)
		fail(c, 429, "at most 10 log streams per build")
		return
	}
	defer counter.Add(-1)
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	c.Writer.Flush()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	cl := c.MustGet("claims").(*auth.Claims)
	truncated := false
	for {
		if !a.sessionValid(cl) {
			return
		}
		if e := a.DB.First(&s, s.ID).Error; e != nil {
			return
		}
		lines, next, e := readLines(s.LogFilePath, off, 2000)
		if e != nil {
			return
		}
		for _, l := range lines {
			b, _ := json.Marshal(l)
			fmt.Fprintf(c.Writer, "id: %d\n", l.Cursor)
			if _, e = fmt.Fprintf(c.Writer, "data: %s\n\n", b); e != nil {
				return
			}
		}
		off = next
		if s.Truncated && !truncated {
			fmt.Fprint(c.Writer, "event: truncated\ndata: {}\n\n")
			truncated = true
		}
		if storage.Terminal(s.Status) && len(lines) < 2000 {
			fmt.Fprint(c.Writer, "event: done\ndata: {}\n\n")
			c.Writer.Flush()
			return
		}
		c.Writer.Flush()
		select {
		case <-c.Request.Context().Done():
			return
		case <-tick.C:
		case <-ping.C:
			if !a.sessionValid(cl) {
				fmt.Fprint(c.Writer, "event: expired\ndata: {}\n\n")
				c.Writer.Flush()
				return
			}
			fmt.Fprint(c.Writer, ": ping\n\n")
			c.Writer.Flush()
		}
	}
}
