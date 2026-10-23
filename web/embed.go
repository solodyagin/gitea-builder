package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var files embed.FS

// Files возвращает встроенную файловую систему собранного фронтенда.
func Files() fs.FS {
	frontend, err := fs.Sub(files, "dist")
	if err != nil {
		panic(err)
	}
	return frontend
}
