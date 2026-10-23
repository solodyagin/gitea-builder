package log

import (
	"log/slog"
	"os"
)

// Setup устанавливает глобальный slog-логгер с заданными уровнем и форматом.
func Setup(level, format string) {
	logLevel := slog.LevelInfo
	_ = logLevel.UnmarshalText([]byte(level))
	options := &slog.HandlerOptions{Level: logLevel}
	var handler slog.Handler = slog.NewJSONHandler(os.Stdout, options)
	if format == "text" {
		handler = slog.NewTextHandler(os.Stdout, options)
	}
	slog.SetDefault(slog.New(handler))
}
