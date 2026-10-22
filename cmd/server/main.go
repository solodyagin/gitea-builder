package main

import (
	"flag"
	"log/slog"
	"os"

	"gitea-builder/internal/app"
)

func main() {
	config := flag.String("config", "./config.yaml", "config file")
	port := flag.Int("port", 0, "port override")
	flag.Parse()
	if e := app.Run(*config, *port); e != nil {
		slog.Error("server failed", "error", e)
		os.Exit(1)
	}
}
