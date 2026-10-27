package builder

import (
	"reflect"
	"testing"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

func TestGoModuleEnvironmentInheritanceAndIsolation(t *testing.T) {
	configuration := new(config.Config)
	docker := &Docker{Config: configuration}
	if got := docker.goModuleEnvironment(storage.Project{}); len(got) != 0 {
		t.Fatalf("defaults overridden: %v", got)
	}
	configuration.Builder.GoProxy = "https://server.example.org,direct"
	configuration.Builder.GoNoProxy = "server.example.org/*"
	configuration.Builder.GoNoSumDB = "server.example.org/*"
	for _, scenario := range []struct {
		project storage.Project
		want    []string
	}{
		{storage.Project{GoNoProxy: "none"}, []string{"GOPROXY=https://server.example.org,direct", "GONOPROXY=none", "GONOSUMDB=server.example.org/*"}},
		{storage.Project{GoProxy: "direct", GoNoSumDB: "project.example.org/*"}, []string{"GOPROXY=direct", "GONOPROXY=server.example.org/*", "GONOSUMDB=project.example.org/*"}},
		{storage.Project{}, []string{"GOPROXY=https://server.example.org,direct", "GONOPROXY=server.example.org/*", "GONOSUMDB=server.example.org/*"}},
	} {
		if got := docker.goModuleEnvironment(scenario.project); !reflect.DeepEqual(got, scenario.want) {
			t.Fatalf("environment %v, want %v", got, scenario.want)
		}
	}
}
