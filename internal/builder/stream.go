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
	file      *os.File
	db        *gorm.DB
	step      storage.Step
	tail      []string
	size      int64
	truncated bool
	err       error
	stop      chan struct{}
	done      chan struct{}
}

// NewLog открывает журнал шага и запускает периодическое сохранение его метаданных.
func NewLog(db *gorm.DB, dir string, step storage.Step) (*Log, error) {
	logPath := filepath.Join(dir, itoa(step.BuildID), itoa(step.ID)+".log")
	if operationErr := os.MkdirAll(filepath.Dir(logPath), 0o700); operationErr != nil {
		return nil, operationErr
	}
	logFile, operationErr := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if operationErr != nil {
		return nil, operationErr
	}
	if operationErr = db.Model(&step).Update("log_file_path", logPath).Error; operationErr != nil {
		logFile.Close()
		return nil, operationErr
	}
	buildLog := &Log{file: logFile, db: db, step: step, stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(buildLog.done)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-buildLog.stop:
				return
			case <-ticker.C:
				buildLog.mu.Lock()
				tail, _ := json.Marshal(buildLog.tail)
				err := buildLog.db.Model(&buildLog.step).Updates(map[string]any{"log_size": buildLog.size, "tail": string(tail), "truncated": buildLog.truncated}).Error
				if err != nil {
					buildLog.err = err
				}
				buildLog.mu.Unlock()
			}
		}
	}()
	return buildLog, nil
}

// Line добавляет JSONL-строку и обновляет хвост журнала в пределах лимита размера.
func (buildLog *Log) Line(stream, line string) {
	buildLog.mu.Lock()
	defer buildLog.mu.Unlock()
	if buildLog.truncated || buildLog.err != nil {
		return
	}
	encodedLine, _ := json.Marshal(LogLine{TS: time.Now().UTC(), Stream: stream, Line: line})
	encodedLine = append(encodedLine, '\n')
	if buildLog.size+int64(len(encodedLine)) > MaxLogSize {
		buildLog.truncated = true
		buildLog.db.Model(&buildLog.step).Update("truncated", true)
		return
	}
	bytesWritten, operationErr := buildLog.file.Write(encodedLine)
	if operationErr != nil {
		buildLog.err = operationErr
		return
	}
	buildLog.size += int64(bytesWritten)
	buildLog.tail = append(buildLog.tail, string(encodedLine))
	if len(buildLog.tail) > 500 {
		buildLog.tail = buildLog.tail[len(buildLog.tail)-500:]
	}
}

// Close останавливает фоновое сохранение, закрывает файл и записывает итоговые метаданные.
func (buildLog *Log) Close() error {
	close(buildLog.stop)
	<-buildLog.done
	buildLog.mu.Lock()
	defer buildLog.mu.Unlock()
	operationErr := buildLog.file.Close()
	tail, _ := json.Marshal(buildLog.tail)
	result := buildLog.db.Model(&buildLog.step).Updates(map[string]any{"log_size": buildLog.size, "tail": string(tail), "truncated": buildLog.truncated})
	if buildLog.err != nil {
		return buildLog.err
	}
	if operationErr != nil {
		return operationErr
	}
	return result.Error
}

type lineWriter struct {
	log    *Log
	stream string
	buf    []byte
}

// Writer создаёт буферизованный построчный writer для выбранного потока.
func (buildLog *Log) Writer(stream string) io.WriteCloser {
	return &lineWriter{log: buildLog, stream: stream}
}

// Write разбивает входные данные на строки, ограничивая размер буфера.
func (writer *lineWriter) Write(data []byte) (int, error) {
	bytesReceived := len(data)
	for len(data) > 0 {
		take := len(data)
		if take > 8192 {
			take = 8192
		}
		writer.buf = append(writer.buf, data[:take]...)
		data = data[take:]
		for {
			newlineIndex := bytes.IndexByte(writer.buf, '\n')
			if newlineIndex < 0 {
				break
			}
			writer.log.Line(writer.stream, string(writer.buf[:newlineIndex]))
			writer.buf = writer.buf[newlineIndex+1:]
		}
		if len(writer.buf) >= 8192 {
			writer.log.Line(writer.stream, string(writer.buf))
			writer.buf = nil
		}
	}
	return bytesReceived, nil
}

// Close записывает оставшийся фрагмент строки.
func (writer *lineWriter) Close() error {
	if len(writer.buf) > 0 {
		writer.log.Line(writer.stream, string(writer.buf))
		writer.buf = nil
	}
	return nil
}
