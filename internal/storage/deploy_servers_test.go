package storage_test

import (
	"testing"

	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func TestResolveDeployServerRejectsSingleSSH(t *testing.T) {
	db := testutil.DB(t)
	server := storage.DeployServer{Name: "legacy", Kind: "ssh", Host: "example.org", Port: 22, User: "deploy"}
	if err := db.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	for _, project := range []storage.Project{
		{DeployHost: "example.org", DeployUser: "deploy", DeployPort: 22},
		{DeployServerID: &server.ID},
	} {
		if err := storage.ResolveDeployServer(db, &project); err == nil {
			t.Fatal("single SSH deployment was resolved")
		}
	}
	project := storage.Project{DeployTargets: []storage.DeployTarget{{ServerID: server.ID, Artifact: "app", DeployPath: "/opt/app", ServiceName: "app.service"}}}
	if err := storage.ResolveDeployServer(db, &project); err != nil {
		t.Fatal(err)
	}
	targets, err := storage.ResolveDeployTargets(db, project)
	if err != nil || len(targets) != 1 || targets[0].Project.DeployHost != server.Host {
		t.Fatal("explicit target unavailable", err)
	}
}
