package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var files embed.FS

func Files() fs.FS {
	f, e := fs.Sub(files, "dist")
	if e != nil {
		panic(e)
	}
	return f
}
