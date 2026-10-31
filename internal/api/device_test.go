package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"gitea-builder/internal/auth"
	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func identityConfig() config.Zitadel {
	return config.Zitadel{Enabled: true, Issuer: "https://identity.example", ClientID: "device-client", RoleMapping: map[string]config.ZitadelRole{
		"viewer": {Role: "viewer"}, "admin": {Role: "admin"}, "developer": {Role: "viewer", CanCreateProjects: true}, "operator": {Role: "operator", CanCancelSharedTasks: true},
	}}
}

func provisionForTest(t *testing.T, serverAPI *API, result auth.DeviceResult) (storage.User, bool) {
	t.Helper()
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest("POST", "/api/auth/zitadel/token", nil)
	var user storage.User
	var allowed bool
	if err := storage.UserTransaction(serverAPI.DB, func(transaction *gorm.DB) error {
		var err error
		user, allowed, err = serverAPI.provisionZitadel(context, transaction, result)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return user, allowed
}

func TestZitadelLoginAutocreatesVerifiedIdentity(t *testing.T) {
	serverAPI, handler, _, _ := fixture(t)
	provider := testutil.OIDC(t)
	serverAPI.Config.Zitadel = identityConfig()
	serverAPI.Config.Zitadel.Issuer = provider.URL
	serverAPI.DeviceFlow = auth.NewDeviceFlow(serverAPI.Config.Zitadel)
	output := captureAuthenticationLogs(t)
	start := req(handler, "POST", "/api/auth/zitadel/device", "", "{}")
	if start.Code != 200 {
		t.Fatal(start.Code, start.Body.String())
	}
	var authorization auth.DeviceAuthorization
	if err := json.Unmarshal(start.Body.Bytes(), &authorization); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"flow_id":%q}`, authorization.FlowID)
	if early := req(handler, "POST", "/api/auth/zitadel/token", "", body); !strings.Contains(early.Body.String(), "authorization_pending") {
		t.Fatal(early.Body.String())
	}
	time.Sleep(5100 * time.Millisecond)
	response := req(handler, "POST", "/api/auth/zitadel/token", "", body)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var tokens auth.Tokens
	if err := json.Unmarshal(response.Body.Bytes(), &tokens); err != nil {
		t.Fatal(err)
	}
	if tokens.Access == "" || tokens.Refresh != "" || len(response.Result().Cookies()) != 1 || !response.Result().Cookies()[0].HttpOnly {
		t.Fatal("incorrect session exposure")
	}
	me := req(handler, "GET", "/api/me", tokens.Access, "")
	if me.Code != 200 || !strings.Contains(me.Body.String(), `"username":"external-user"`) {
		t.Fatal(me.Body.String())
	}
	if replay := req(handler, "POST", "/api/auth/zitadel/token", "", body); replay.Code != 404 {
		t.Fatal(replay.Code)
	}
	assertAuthenticationSecretsAbsent(t, output, authorization.FlowID, authorization.UserCode, "never-expose", provider.Subject, tokens.Access, response.Result().Cookies()[0].Value)
	var user storage.User
	if err := serverAPI.DB.Where("zitadel_subject = ?", provider.Subject).First(&user).Error; err != nil || user.PasswordHash != "" {
		t.Fatal("autocreated password", err)
	}
}

func TestZitadelPermissionSyncAndDisabledIdentity(t *testing.T) {
	serverAPI, _, _, _ := fixture(t)
	serverAPI.Config.Zitadel = identityConfig()
	result := auth.DeviceResult{Issuer: serverAPI.Config.Zitadel.Issuer, Subject: "subject-1", Username: "admin", Roles: []string{"viewer", "developer", "operator", "admin", "unknown"}}
	user, allowed := provisionForTest(t, serverAPI, result)
	if !allowed || user.Role != "admin" || !user.CanCreateProjects || !user.CanCancelSharedTasks || user.Username == "admin" || user.PasswordHash != "" {
		t.Fatal(user, allowed)
	}
	tokens, err := serverAPI.Auth.Issue(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	result.Roles = []string{"viewer"}
	result.Username = "changed-name"
	same, allowed := provisionForTest(t, serverAPI, result)
	if !allowed || same.ID != user.ID || same.Username != user.Username || same.Role != "viewer" || same.CanCreateProjects || same.CanCancelSharedTasks {
		t.Fatal(same, allowed)
	}
	if _, err := serverAPI.Auth.Parse(tokens.Access, "access"); err == nil {
		t.Fatal("old elevated session survived")
	}
	tokens, err = serverAPI.Auth.Issue(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	result.Roles = nil
	if _, allowed := provisionForTest(t, serverAPI, result); allowed {
		t.Fatal("missing roles allowed")
	}
	if _, err := serverAPI.Auth.Parse(tokens.Access, "access"); err == nil {
		t.Fatal("removed roles left session active")
	}
	result.Subject = "unassigned"
	if _, allowed := provisionForTest(t, serverAPI, result); allowed {
		t.Fatal("unassigned user allowed")
	}
	var count int64
	serverAPI.DB.Model(&storage.User{}).Count(&count)
	if count != 2 {
		t.Fatal("unassigned user created", count)
	}
	result.Roles = []string{"viewer"}
	result.Subject = "subject-1"
	if err := storage.DisableIdentity(serverAPI.DB, user); err != nil {
		t.Fatal(err)
	}
	if _, allowed := provisionForTest(t, serverAPI, result); allowed {
		t.Fatal("disabled identity allowed")
	}
}

func TestZitadelBindingConversionAndDeletion(t *testing.T) {
	serverAPI, handler, project, admin := fixture(t)
	serverAPI.Config.Zitadel = identityConfig()
	created := req(handler, "POST", "/api/users", admin, `{"username":"local-person","role":"viewer","password":"previous-password"}`)
	if created.Code != 201 {
		t.Fatal(created.Code, created.Body.String())
	}
	var user storage.User
	json.Unmarshal(created.Body.Bytes(), &user)
	project.OwnerID = &user.ID
	if err := serverAPI.DB.Save(&project).Error; err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/users/%d", user.ID)
	old, _ := serverAPI.Auth.Issue(user.ID)
	linked := req(handler, "PATCH", path, admin, `{"zitadel_subject":"person-id"}`)
	if linked.Code != 200 {
		t.Fatal(linked.Code, linked.Body.String())
	}
	if me := req(handler, "GET", "/api/me", old.Access, ""); me.Code != 401 {
		t.Fatal("binding left session active")
	}
	if login := req(handler, "POST", "/api/auth/login", "", `{"username":"local-person","password":"previous-password"}`); login.Code != 401 {
		t.Fatal("password works while linked")
	}
	if err := serverAPI.DB.First(&user, user.ID).Error; err != nil || user.PasswordHash != "" {
		t.Fatal("old password retained", err)
	}
	token, _ := serverAPI.Auth.Issue(user.ID)
	if forbidden := req(handler, "PATCH", path, token.Access, `{"zitadel_subject":"attacker"}`); forbidden.Code != 403 {
		t.Fatal("viewer changed binding", forbidden.Code)
	}
	if change := req(handler, "POST", "/api/me/password", token.Access, `{"current_password":"previous-password","new_password":"replacement-password"}`); change.Code != 403 {
		t.Fatal(change.Code)
	}
	for _, body := range []string{`{"role":"admin"}`, `{"can_create_projects":true}`, `{"password":"replacement-password"}`, `{"zitadel_subject":""}`, `{"zitadel_subject":"","password":"replacement-password"}`} {
		response := req(handler, "PATCH", path, admin, body)
		if response.Code != 400 {
			t.Fatal(response.Code, response.Body.String())
		}
	}
	// Неизменный subject не переносит привязку на новый issuer.
	serverAPI.Config.Zitadel.Issuer = "https://other.example"
	same := req(handler, "PATCH", path, admin, `{"zitadel_subject":"person-id","role":"viewer","can_create_projects":false}`)
	if same.Code != 200 || !strings.Contains(same.Body.String(), `"zitadel_issuer":"https://identity.example"`) {
		t.Fatal(same.Body.String())
	}
	conversion := req(handler, "PATCH", path, admin, `{"zitadel_subject":"","password":"replacement-password","role":"viewer","can_create_projects":true}`)
	if conversion.Code != 200 {
		t.Fatal(conversion.Code, conversion.Body.String())
	}
	var converted storage.User
	if err := serverAPI.DB.First(&converted, user.ID).Error; err != nil || converted.ID != user.ID || converted.ZitadelSubject != "" || !converted.CanCreateProjects || bcrypt.CompareHashAndPassword([]byte(converted.PasswordHash), []byte("replacement-password")) != nil {
		t.Fatal("conversion failed", err)
	}
	if login := req(handler, "POST", "/api/auth/login", "", `{"username":"local-person","password":"replacement-password"}`); login.Code != 200 {
		t.Fatal(login.Code, login.Body.String())
	}
	var savedProject storage.Project
	if err := serverAPI.DB.First(&savedProject, project.ID).Error; err != nil || savedProject.OwnerID == nil || *savedProject.OwnerID != user.ID {
		t.Fatal("conversion changed project ownership", err)
	}
	result := auth.DeviceResult{Issuer: "https://identity.example", Subject: "person-id", Roles: []string{"viewer"}}
	if _, allowed := provisionForTest(t, serverAPI, result); allowed {
		t.Fatal("converted identity recreated")
	}
	serverAPI.Config.Zitadel.Issuer = result.Issuer
	if relink := req(handler, "PATCH", path, admin, `{"zitadel_subject":"person-id"}`); relink.Code != 200 {
		t.Fatal(relink.Code, relink.Body.String())
	}
	sameUser, allowed := provisionForTest(t, serverAPI, result)
	if !allowed || sameUser.ID != user.ID {
		t.Fatal("explicit relink failed")
	}
	if duplicate := req(handler, "POST", "/api/users", admin, `{"username":"duplicate","zitadel_subject":"person-id"}`); duplicate.Code != 409 {
		t.Fatal("duplicate identity accepted", duplicate.Code)
	}
	if rejected := req(handler, "DELETE", path, admin, ""); rejected.Code != 409 {
		t.Fatal("owner deletion without transfer accepted", rejected.Code)
	}
	if _, allowed := provisionForTest(t, serverAPI, result); !allowed {
		t.Fatal("failed deletion disabled identity")
	}
	if deleted := req(handler, "DELETE", path, admin, `{"transfer_owner_id":1}`); deleted.Code != 204 {
		t.Fatal(deleted.Code, deleted.Body.String())
	}
	if _, allowed := provisionForTest(t, serverAPI, result); allowed {
		t.Fatal("deleted identity recreated")
	}
}

func TestLastLocalAdministratorCannotBeLinkedOrDemoted(t *testing.T) {
	serverAPI, handler, _, admin := fixture(t)
	serverAPI.Config.Zitadel = identityConfig()
	for _, body := range []string{`{"zitadel_subject":"admin-id"}`, `{"role":"viewer"}`} {
		response := req(handler, "PATCH", "/api/users/1", admin, body)
		if response.Code != 409 {
			t.Fatal(response.Code, response.Body.String())
		}
	}
	// Внешний администратор не заменяет резервного локального.
	external := storage.User{Username: "external-admin", Role: "admin", ZitadelSubject: "external", ZitadelIssuer: serverAPI.Config.Zitadel.Issuer}
	user, token := permissionUser(t, serverAPI, external)
	if response := req(handler, http.MethodDelete, "/api/users/1", token, ""); response.Code != 409 {
		t.Fatal(response.Code, response.Body.String())
	}
	if user.ID == 0 {
		t.Fatal("missing external administrator")
	}
}

func TestConcurrentZitadelProvisioningCreatesOneUser(t *testing.T) {
	serverAPI, _, _, _ := fixture(t)
	serverAPI.Config.Zitadel = identityConfig()
	result := auth.DeviceResult{Issuer: serverAPI.Config.Zitadel.Issuer, Subject: "concurrent-subject", Roles: []string{"viewer"}}
	secondDB, err := storage.Open("sqlite", serverAPI.DB.Dialector.(*sqlite.Dialector).DSN)
	if err != nil {
		t.Fatal(err)
	}
	connection, _ := secondDB.DB()
	defer connection.Close()
	secondAPI := &API{DB: secondDB, Config: serverAPI.Config}
	var workers sync.WaitGroup
	errors := make(chan error, 8)
	for index := range 8 {
		workerAPI := serverAPI
		if index%2 == 1 {
			workerAPI = secondAPI
		}
		workers.Go(func() {
			context, _ := gin.CreateTestContext(httptest.NewRecorder())
			context.Request = httptest.NewRequest("POST", "/api/auth/zitadel/token", nil)
			errors <- storage.UserTransaction(workerAPI.DB, func(transaction *gorm.DB) error {
				_, allowed, err := workerAPI.provisionZitadel(context, transaction, result)
				if err == nil && !allowed {
					return fmt.Errorf("identity denied")
				}
				return err
			})
		})
	}
	workers.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
	var count int64
	serverAPI.DB.Model(&storage.User{}).Where("zitadel_subject = ?", result.Subject).Count(&count)
	if count != 1 {
		t.Fatal("duplicate users", count)
	}
}

func TestZitadelLoginAndConversionDoNotResurrectSessions(t *testing.T) {
	serverAPI, handler, _, admin := fixture(t)
	serverAPI.Config.Zitadel = identityConfig()
	result := auth.DeviceResult{Issuer: serverAPI.Config.Zitadel.Issuer, Subject: "race-subject", Roles: []string{"viewer"}}
	user, allowed := provisionForTest(t, serverAPI, result)
	if !allowed {
		t.Fatal("initial provisioning denied")
	}
	start := make(chan struct{})
	outcome := make(chan error, 1)
	go func() {
		<-start
		context, _ := gin.CreateTestContext(httptest.NewRecorder())
		context.Request = httptest.NewRequest("POST", "/api/auth/zitadel/token", nil)
		outcome <- storage.UserTransaction(serverAPI.DB, func(transaction *gorm.DB) error {
			current, allowed, err := serverAPI.provisionZitadel(context, transaction, result)
			if err != nil || !allowed {
				return err
			}
			service := auth.Service{DB: transaction, Config: serverAPI.Config}
			_, err = service.Issue(current.ID)
			return err
		})
	}()
	close(start)
	response := req(handler, "PATCH", fmt.Sprintf("/api/users/%d", user.ID), admin, `{"zitadel_subject":"","password":"converted-password","role":"viewer"}`)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	if err := <-outcome; err != nil {
		t.Fatal(err)
	}
	var active int64
	if err := serverAPI.DB.Model(&storage.Session{}).Where("user_id = ? AND revoked = ?", user.ID, false).Count(&active).Error; err != nil || active != 0 {
		t.Fatal("external session survived conversion", active, err)
	}
}

func TestLocalPasswordLoginCannotSurviveZitadelBinding(t *testing.T) {
	serverAPI, handler, _, admin := fixture(t)
	serverAPI.Config.Zitadel = identityConfig()
	created := req(handler, "POST", "/api/users", admin, `{"username":"password-race","password":"previous-password","role":"viewer"}`)
	if created.Code != 201 {
		t.Fatal(created.Code, created.Body.String())
	}
	var user storage.User
	if err := json.Unmarshal(created.Body.Bytes(), &user); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	outcome := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		<-start
		outcome <- req(handler, "POST", "/api/auth/login", "", `{"username":"password-race","password":"previous-password"}`)
	}()
	close(start)
	response := req(handler, "PATCH", fmt.Sprintf("/api/users/%d", user.ID), admin, `{"zitadel_subject":"password-race-subject"}`)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	login := <-outcome
	if login.Code != 200 && login.Code != 401 {
		t.Fatal(login.Code, login.Body.String())
	}
	var active int64
	if err := serverAPI.DB.Model(&storage.Session{}).Where("user_id = ? AND revoked = ?", user.ID, false).Count(&active).Error; err != nil || active != 0 {
		t.Fatal("password session survived binding", active, err)
	}
}
