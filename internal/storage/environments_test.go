package storage

import "testing"

func TestProjectEnvironmentSelectionAndOperations(t *testing.T) {
	project := Project{IgnoreHAProxyErrors: true, DeployHost: "legacy", HealthCheck: &HealthCheck{URL: "https://legacy/health", ExpectedStatus: 200, TimeoutSeconds: 1, Successes: 1}}
	if _, err := ProjectForEnvironment(project, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := ProjectForEnvironment(project, "staging"); err == nil {
		t.Fatal("unconfigured environment selected")
	}
	project.Environments = &Environments{Staging: EnvironmentConfig{DeployTargets: []DeployTarget{{Artifact: "stage-app"}}}, Production: EnvironmentConfig{DeployTargets: []DeployTarget{{Artifact: "prod-app"}}, AutoRollback: true}}
	for _, name := range []string{"staging", "production"} {
		selected, err := ProjectForEnvironment(project, name)
		if err != nil || !selected.IgnoreHAProxyErrors || selected.DeployHost != "" || selected.DeployServerID != nil || selected.HealthCheck != nil || selected.AutoRollback != (name == "production") {
			t.Fatal("legacy settings leaked into environment", err)
		}
	}
	if project.DeployHost != "legacy" || project.HealthCheck == nil {
		t.Fatal("original settings overwritten")
	}
	if _, err := ProjectForEnvironment(project, "unknown"); err == nil {
		t.Fatal("unknown environment selected")
	}
	for _, scenario := range []struct {
		build  Build
		source *Release
		valid  bool
	}{
		{Build{Environment: "staging"}, nil, true},
		{Build{Environment: "production"}, nil, false},
		{Build{Promotion: true}, nil, false},
		{Build{Environment: "production", Promotion: true}, &Release{Environment: "staging"}, true},
		{Build{Environment: "production", Promotion: true}, &Release{Environment: "production"}, false},
		{Build{Environment: "staging"}, &Release{Environment: "production"}, false},
		{Build{Environment: "production"}, &Release{Environment: "production"}, true},
		{Build{}, &Release{}, true},
	} {
		if err := ValidateReleaseOperation(scenario.build, scenario.source); (err == nil) != scenario.valid {
			t.Fatal("incorrect operation validation", err)
		}
	}
}
