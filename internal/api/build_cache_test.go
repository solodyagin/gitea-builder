package api

import (
	"context"
	"fmt"
	"testing"

	"gitea-builder/internal/buildcache"
	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

func TestClearProjectCachePermissionsBusyAndAudit(t *testing.T) {
	serverAPI, handler, project, admin := fixture(t)
	owner, ownerToken := permissionUser(t, serverAPI, storage.User{Username: "cache-owner", Role: "viewer"})
	_, otherToken := permissionUser(t, serverAPI, storage.User{Username: "cache-other", Role: "developer"})
	project.OwnerID = &owner.ID
	if err := serverAPI.DB.Save(&project).Error; err != nil {
		t.Fatal(err)
	}
	// При отсутствии записи очистка не обращается к Docker.
	serverAPI.Cache = buildcache.New(serverAPI.DB, nil, config.BuildCache{})
	endpoint := fmt.Sprintf("/api/projects/%d/cache", project.ID)
	for _, check := range []struct {
		token  string
		status int
	}{{"", 401}, {otherToken, 403}, {ownerToken, 204}, {admin, 204}} {
		response := req(handler, "DELETE", endpoint, check.token, "")
		if response.Code != check.status {
			t.Fatal(response.Code, response.Body.String())
		}
	}
	if response := req(handler, "DELETE", "/api/projects/99999/cache", admin, ""); response.Code != 404 {
		t.Fatal(response.Code)
	}
	var count int64
	if err := serverAPI.DB.Model(&storage.AuditEvent{}).Where("action = ?", "project.cache.clear").Count(&count).Error; err != nil || count != 4 {
		t.Fatal(count, err)
	}
	serverAPI.Cache = nil
	if response := req(handler, "DELETE", endpoint, admin, ""); response.Code != 503 {
		t.Fatal(response.Code)
	}
	serverAPI.Cache = unavailableCache{err: buildcache.ErrBusy}
	if response := req(handler, "DELETE", endpoint, ownerToken, ""); response.Code != 409 {
		t.Fatal(response.Code, response.Body.String())
	}
}

type unavailableCache struct{ err error }

func (cache unavailableCache) Clear(context.Context, uint) error { return cache.err }
