package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"

	"gitea-builder/internal/app"
	"gitea-builder/internal/buildinfo"
)

// main выводит версию без инициализации зависимостей либо запускает сервер.
func main() {
	config := flag.String("config", "./config.yaml", "config file")
	port := flag.Int("port", 0, "port override")
	showVersion := flag.Bool("version", false, "print build version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(buildinfo.Version())
		return
	}
	slog.Info("server starting", "version", buildinfo.Version())

	if err := app.Run(*config, *port); err != nil {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}
