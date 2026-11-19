package web

import (
	"embed"
	"io/fs"
)

//go:embed all:app*
var files embed.FS

// Files возвращает встроенную файловую систему собранного фронтенда.
func Files() fs.FS {
	frontend, err := fs.Sub(files, "app")
	if err != nil {
		panic(err)
	}
	return frontend
}
