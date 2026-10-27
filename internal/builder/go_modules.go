package builder

import "gitea-builder/internal/storage"

// goModuleEnvironment независимо наследует настройки сервера; пустые значения оставляют настройки Go в образе.
func (docker *Docker) goModuleEnvironment(project storage.Project) []string {
	var environment []string
	for _, setting := range []struct{ name, project, server string }{
		{"GOPROXY", project.GoProxy, docker.Config.Builder.GoProxy},
		{"GONOPROXY", project.GoNoProxy, docker.Config.Builder.GoNoProxy},
		{"GONOSUMDB", project.GoNoSumDB, docker.Config.Builder.GoNoSumDB},
	} {
		value := setting.project
		if value == "" {
			value = setting.server
		}
		if value != "" {
			environment = append(environment, setting.name+"="+value)
		}
	}
	return environment
}
