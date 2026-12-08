package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"gitea-builder/internal/config"
	"gitea-builder/internal/notifications"
	"gitea-builder/internal/storage"
)

func TestPersonalSubscriptionViewerAndIsolation(t *testing.T) {
	api, handler, project, admin := fixture(t)
	user := storage.User{Username: "viewer", Role: "viewer"}
	api.DB.Create(&user)
	tokens, _ := api.Auth.Issue(user.ID)
	path := fmt.Sprintf("/api/projects/%d/email-subscription", project.ID)
	body := `{"mode":"custom","events":["build.failed"],"environments":[""]}`
	if response := req(handler, "PUT", path, tokens.Access, body); response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	if response := req(handler, "GET", path, admin, ""); response.Code != 200 || !strings.Contains(response.Body.String(), `"mode":"inherit"`) {
		t.Fatal("another account saw viewer settings")
	}
	owner := storage.User{Username: "owner", Role: "viewer"}
	api.DB.Create(&owner)
	api.DB.Model(&project).Update("owner_id", owner.ID)
	if response := req(handler, "PUT", path, tokens.Access, body); response.Code != 404 {
		t.Fatal("private subscription accessible", response.Code)
	}
	if response := req(handler, "GET", path, "", ""); response.Code != 401 {
		t.Fatal("anonymous subscription allowed")
	}
}

func TestPersonalProfileCannotSetEmailOrAnotherUser(t *testing.T) {
	api, handler, _, admin := fixture(t)
	body := `{"enabled":true,"subscribed":true,"events":["build.failed"],"environments":[""],"email":"attacker@example.com","email_version":999,"user_id":999}`
	response := req(handler, "PUT", "/api/me/notifications", admin, body)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var profiles []storage.NotificationProfile
	api.DB.Find(&profiles)
	if len(profiles) != 1 || profiles[0].Email != "" || profiles[0].UserID == 999 || profiles[0].EmailVersion != 1 {
		t.Fatal("protected fields overwritten")
	}
	for _, invalid := range []string{`{}`, `{"events":["invalid"],"environments":[""]}`, `{"events":["build.failed"],"environments":["invalid"]}`, `{"events":["build.failed","build.failed"],"environments":[""]}`} {
		if response := req(handler, "PUT", "/api/me/notifications", admin, invalid); response.Code != 400 {
			t.Fatal("invalid filters accepted")
		}
	}
	response = req(handler, "GET", "/api/me/notifications", admin, "")
	for _, secret := range []string{"verification_hash", "email_version", "revision", "smtp", "password"} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatal("profile leaked internal state")
		}
	}
}

func TestEmailVerificationSwapUniquenessAndMute(t *testing.T) {
	api, handler, _, admin := fixture(t)
	var user storage.User
	api.DB.First(&user)
	profile := notifications.DefaultProfile(user.ID)
	profile.Email = "old@example.com"
	profile.Subscribed = true
	token := strings.Repeat("a", 43)
	expires := time.Now().Add(time.Hour)
	profile.PendingEmail = "new@example.com"
	profile.VerificationHash = notifications.TokenHash(token)
	profile.VerificationExpiresAt = &expires
	api.DB.Create(&profile)
	other := storage.User{Username: "other", Role: "viewer"}
	api.DB.Create(&other)
	otherProfile := notifications.DefaultProfile(other.ID)
	otherProfile.PendingEmail = "new@example.com"
	otherProfile.VerificationHash = notifications.TokenHash(strings.Repeat("b", 43))
	otherProfile.VerificationExpiresAt = &expires
	api.DB.Create(&otherProfile)
	before := req(handler, "GET", "/api/me/notifications", admin, "")
	if !strings.Contains(before.Body.String(), `"email":"old@example.com"`) {
		t.Fatal("pending address replaced verified email")
	}
	// Два подтверждения одного адреса выполняются одновременно: побеждает ровно один аккаунт.
	codes := make(chan int, 2)
	var wait sync.WaitGroup
	for _, token := range []string{token, strings.Repeat("b", 43)} {
		wait.Add(1)
		go func() {
			defer wait.Done()
			response := req(handler, "POST", "/api/email/confirm", "", fmt.Sprintf(`{"token":%q}`, token))
			codes <- response.Code
		}()
	}
	wait.Wait()
	close(codes)
	success := 0
	for code := range codes {
		if code == 200 {
			success++
		} else if code != 400 {
			t.Fatal(code)
		}
	}
	if success != 1 {
		t.Fatal("address claimed by multiple accounts", success)
	}
	api.DB.First(&profile, "user_id = ?", user.ID)
	if profile.Enabled {
		t.Fatal("verification enabled muted mail")
	}
	var confirmed int64
	api.DB.Model(&storage.NotificationProfile{}).Where("email = ?", "new@example.com").Count(&confirmed)
	if confirmed != 1 {
		t.Fatal("verified uniqueness lost")
	}
	if response := req(handler, "POST", "/api/email/confirm", "", `{"token":"bad"}`); response.Code != 400 {
		t.Fatal("bad token accepted")
	}
}

func TestEmailUnsubscribeIsExplicitAndScoped(t *testing.T) {
	api, handler, project, _ := fixture(t)
	var user storage.User
	api.DB.First(&user)
	profile := notifications.DefaultProfile(user.ID)
	profile.Email = "one@example.com"
	profile.Enabled = true
	profile.Subscribed = true
	api.DB.Create(&profile)
	token, _ := notifications.UnsubscribeToken(api.Config.SecretKey, user.ID, project.ID, profile.EmailVersion)
	if response := req(handler, "GET", "/api/email/unsubscribe?token="+token, "", ""); response.Code != 404 {
		t.Fatal("GET action exposed")
	}
	api.DB.First(&profile, "user_id = ?", user.ID)
	if !profile.Enabled {
		t.Fatal("GET muted email")
	}
	response := req(handler, "POST", "/api/email/unsubscribe", "", fmt.Sprintf(`{"token":%q,"scope":"project"}`, token))
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	api.DB.First(&profile, "user_id = ?", user.ID)
	if !profile.Enabled || !profile.Subscribed {
		t.Fatal("project unsubscribe muted global")
	}
	var rule storage.NotificationSubscription
	api.DB.First(&rule)
	if rule.Mode != "off" {
		t.Fatal(rule)
	}
	response = req(handler, "POST", "/api/email/unsubscribe", "", fmt.Sprintf(`{"token":%q,"scope":"all"}`, token))
	if response.Code != 200 {
		t.Fatal(response.Code)
	}
	api.DB.First(&profile, "user_id = ?", user.ID)
	if profile.Enabled || !profile.Subscribed {
		t.Fatal("global mute lost rules")
	}
}

func TestEmailVerificationRequestThrottleAndNoReservation(t *testing.T) {
	api, handler, _, admin := fixture(t)
	api.Config.Notifications = notificationSettings()
	api.Config.Notifications.SMTP.Address = "127.0.0.1:1"
	response := req(handler, "POST", "/api/me/email", admin, `{"email":"New@Example.com"}`)
	if response.Code != 502 {
		t.Fatal(response.Code)
	}
	var user storage.User
	api.DB.First(&user)
	var profile storage.NotificationProfile
	api.DB.First(&profile, "user_id = ?", user.ID)
	if profile.Email != "" || profile.PendingEmail != "new@example.com" || len(profile.VerificationHash) != 64 {
		t.Fatal("pending email invalid")
	}
	if response := req(handler, "POST", "/api/me/email", admin, `{"email":"other@example.com"}`); response.Code != 429 {
		t.Fatal("resend not throttled", response.Code)
	}
	other := storage.User{Username: "second", Role: "viewer"}
	api.DB.Create(&other)
	otherProfile := notifications.DefaultProfile(other.ID)
	otherProfile.Email = profile.PendingEmail
	if err := api.DB.Create(&otherProfile).Error; err != nil {
		t.Fatal("pending address reserved", err)
	}
	response = req(handler, "GET", "/api/me/notifications", admin, "")
	var data map[string]any
	if json.Unmarshal(response.Body.Bytes(), &data) != nil {
		t.Fatal("bad profile JSON")
	}
	if strings.Contains(response.Body.String(), profile.VerificationHash) {
		t.Fatal("verification hash leaked")
	}
}

func TestExpiredVerificationAndOldUnsubscribeCannotChangeProfile(t *testing.T) {
	api, handler, project, _ := fixture(t)
	var user storage.User
	api.DB.First(&user)
	profile := notifications.DefaultProfile(user.ID)
	profile.Email = "old@example.com"
	profile.Enabled = false
	oldUnsubscribe, _ := notifications.UnsubscribeToken(api.Config.SecretKey, user.ID, project.ID, profile.EmailVersion)
	token := strings.Repeat("z", 43)
	expires := time.Now().Add(-time.Minute)
	profile.PendingEmail = "new@example.com"
	profile.VerificationHash = notifications.TokenHash(token)
	profile.VerificationExpiresAt = &expires
	api.DB.Create(&profile)
	body := fmt.Sprintf(`{"token":%q}`, token)
	if response := req(handler, "POST", "/api/email/confirm", "", body); response.Code != 400 {
		t.Fatal("expired verification accepted")
	}
	expires = time.Now().Add(time.Hour)
	api.DB.Model(&profile).Update("verification_expires_at", expires)
	if response := req(handler, "POST", "/api/email/confirm", "", body); response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	if response := req(handler, "POST", "/api/email/confirm", "", body); response.Code != 400 {
		t.Fatal("verification replay accepted")
	}
	api.DB.First(&profile, "user_id = ?", user.ID)
	if profile.Email != "new@example.com" || profile.EmailVersion != 2 || profile.Enabled || profile.PendingEmail != "" || profile.VerificationHash != "" {
		t.Fatal("email swap invalid")
	}
	if response := req(handler, "POST", "/api/email/unsubscribe", "", fmt.Sprintf(`{"token":%q,"scope":"all"}`, oldUnsubscribe)); response.Code != 400 {
		t.Fatal("old address token accepted")
	}
}

func TestManagementHistoryExcludesPersonalDeliveries(t *testing.T) {
	api, handler, project, admin := fixture(t)
	delivery, err := notifications.NewDelivery(notifications.Payload{ProjectID: project.ID, Event: "build.failed"}, config.NotificationChannel{Name: "personal-email"})
	if err != nil {
		t.Fatal(err)
	}
	delivery.Kind = "personal_email"
	delivery.RecipientID = 1
	if err := api.DB.Create(&delivery).Error; err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/projects/%d/notifications/deliveries", project.ID)
	response := req(handler, "GET", path, admin, "")
	if response.Code != 200 || strings.Contains(response.Body.String(), delivery.ID) {
		t.Fatal("personal delivery disclosed to project management")
	}
	response = req(handler, "GET", path+"?cursor="+delivery.ID, admin, "")
	if response.Code != 404 {
		t.Fatal("personal delivery accepted as management cursor", response.Code)
	}
}
