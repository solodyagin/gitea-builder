// Package buildinfo предоставляет версию работающего бинарника.
package buildinfo

import "runtime/debug"

// version задаётся при сборке через -ldflags -X.
var version string

// Version возвращает встроенную версию либо VCS-метаданные бинарника без обращения к Git.
func Version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		info = nil
	}
	return resolve(version, info)
}

// resolve отдаёт приоритет встроенной версии; без метаданных возвращает dev.
func resolve(embedded string, info *debug.BuildInfo) string {
	if embedded != "" {
		return embedded
	}
	if info == nil {
		return "dev"
	}
	var revision string
	var modified bool
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}
	if revision == "" {
		return "dev"
	}
	if len(revision) > 7 {
		revision = revision[:7]
	}
	if modified {
		revision += "-dirty"
	}
	return revision
}
