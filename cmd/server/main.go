package main

import (
	"flag"
	"log/slog"
	"os"

	"gitea-builder/internal/app"
)

// main разбирает параметры и запускает сервер.
func main() {
	config := flag.String("config", "./config.yaml", "config file")
	port := flag.Int("port", 0, "port override")
	flag.Parse()

	if err := app.Run(*config, *port); err != nil {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}
