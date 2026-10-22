package builder

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

const MaxLogSize = 10 * 1024 * 1024

type LogLine struct {
	Cursor int64     `json:"-"`
	TS     time.Time `json:"ts"`
	Stream string    `json:"stream"`
	Line   string    `json:"line"`
}
type Log struct {
	mu        sync.Mutex
	f         *os.File
	db        *gorm.DB
	step      storage.Step
	tail      []string
	size      int64
	truncated bool
	err       error
	stop      chan struct{}
	done      chan struct{}
}

func NewLog(db *gorm.DB, dir string, step storage.Step) (*Log, error) {
	p := filepath.Join(dir, itoa(step.BuildID), itoa(step.ID)+".log")
	if e := os.MkdirAll(filepath.Dir(p), 0o700); e != nil {
		return nil, e
	}
	f, e := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if e != nil {
		return nil, e
	}
	if e = db.Model(&step).Update("log_file_path", p).Error; e != nil {
		f.Close()
		return nil, e
	}
	l := &Log{f: f, db: db, step: step, stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(l.done)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-l.stop:
				return
			case <-ticker.C:
				l.mu.Lock()
				tail, _ := json.Marshal(l.tail)
				err := l.db.Model(&l.step).Updates(map[string]any{"log_size": l.size, "tail": string(tail), "truncated": l.truncated}).Error
				if err != nil {
					l.err = err
				}
				l.mu.Unlock()
			}
		}
	}()
	return l, nil
}

func (l *Log) Line(stream, s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.truncated || l.err != nil {
		return
	}
	b, _ := json.Marshal(LogLine{TS: time.Now().UTC(), Stream: stream, Line: s})
	b = append(b, '\n')
	if l.size+int64(len(b)) > MaxLogSize {
		l.truncated = true
		l.db.Model(&l.step).Update("truncated", true)
		return
	}
	n, e := l.f.Write(b)
	if e != nil {
		l.err = e
		return
	}
	l.size += int64(n)
	l.tail = append(l.tail, string(b))
	if len(l.tail) > 500 {
		l.tail = l.tail[len(l.tail)-500:]
	}
}

func (l *Log) Close() error {
	close(l.stop)
	<-l.done
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.f.Close()
	tail, _ := json.Marshal(l.tail)
	r := l.db.Model(&l.step).Updates(map[string]any{"log_size": l.size, "tail": string(tail), "truncated": l.truncated})
	if l.err != nil {
		return l.err
	}
	if e != nil {
		return e
	}
	return r.Error
}

type lineWriter struct {
	log    *Log
	stream string
	buf    []byte
}

func (l *Log) Writer(stream string) io.WriteCloser { return &lineWriter{log: l, stream: stream} }
func (w *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		take := len(p)
		if take > 8192 {
			take = 8192
		}
		w.buf = append(w.buf, p[:take]...)
		p = p[take:]
		for {
			idx := bytes.IndexByte(w.buf, '\n')
			if idx < 0 {
				break
			}
			w.log.Line(w.stream, string(w.buf[:idx]))
			w.buf = w.buf[idx+1:]
		}
		if len(w.buf) >= 8192 {
			w.log.Line(w.stream, string(w.buf))
			w.buf = nil
		}
	}
	return n, nil
}

func (w *lineWriter) Close() error {
	if len(w.buf) > 0 {
		w.log.Line(w.stream, string(w.buf))
		w.buf = nil
	}
	return nil
}
