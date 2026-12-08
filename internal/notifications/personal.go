package notifications

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gitea-builder/internal/storage"
)

var ErrInvalidToken = errors.New("invalid or expired email token")

// DefaultProfile задаёт выключенную подписку без неявного согласия пользователя.
func DefaultProfile(userID uint) storage.NotificationProfile {
	return storage.NotificationProfile{UserID: userID, EmailVersion: 1, Revision: 1, Events: []string{"build.failed", "build.recovered"}, Environments: []string{"", "staging", "production"}}
}

// Profile создаёт профиль внутри общей блокировки пользователей вызывающей транзакции.
func Profile(transaction *gorm.DB, userID uint) (storage.NotificationProfile, error) {
	profile := DefaultProfile(userID)
	if err := transaction.Clauses(clause.OnConflict{DoNothing: true}).Create(&profile).Error; err != nil {
		return profile, err
	}
	err := transaction.First(&profile, "user_id = ?", userID).Error
	return profile, err
}

// NormalizeEmail принимает один ASCII-адрес без отображаемого имени и нормализует регистр.
func NormalizeEmail(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if len(value) > 254 || value == "" {
		return "", errors.New("invalid email")
	}
	for _, character := range value {
		if character <= 32 || character >= 127 {
			return "", errors.New("invalid email")
		}
	}
	parsed, err := mail.ParseAddress(value)
	if err != nil || parsed.Name != "" || parsed.Address != value {
		return "", errors.New("invalid email")
	}
	return value, nil
}

// RandomToken выдаёт непредсказуемый токен; в БД сохраняется только его хеш.
func RandomToken() (string, error) {
	data := make([]byte, 32)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

// TokenHash не позволяет использовать утечку БД для подтверждения адреса.
func TokenHash(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

// LatestEvent исключает воспроизведение накопленных событий после изменения подписки.
func LatestEvent(transaction *gorm.DB) (uint, error) {
	var latest uint
	err := transaction.Model(&storage.BuildEvent{}).Select("COALESCE(MAX(id),0)").Scan(&latest).Error
	return latest, err
}

// Visible соблюдает те же правила доступа, что и API проектов, включая администратора.
func Visible(user storage.User, project storage.Project) bool {
	return user.ID != 0 && (user.Role == "admin" || project.OwnerID == nil || *project.OwnerID == user.ID)
}

// Effective проверяет приоритет общего выключателя, исключений проекта и отсечки событий.
func Effective(profile storage.NotificationProfile, rule storage.NotificationSubscription, eventID uint, payload Payload) bool {
	if !profile.Enabled || profile.Email == "" || eventID <= profile.AfterEventID || (rule.UserID != 0 && eventID <= rule.AfterEventID) {
		return false
	}
	events, environments := profile.Events, profile.Environments
	switch rule.Mode {
	case "off":
		return false
	case "custom":
		events, environments = rule.Events, rule.Environments
	default:
		if !profile.Subscribed {
			return false
		}
	}
	return slices.Contains(environments, payload.Environment) && Matches(events, payload.Events)
}

// PreferenceHash связывает доставку с версией общих настроек и исключения проекта.
func PreferenceHash(profile storage.NotificationProfile, rule storage.NotificationSubscription) string {
	return TokenHash(fmt.Sprintf("%d:%d:%d:%d:%s", profile.UserID, profile.Revision, profile.EmailVersion, rule.Revision, rule.Mode))
}

type unsubscribeClaims struct {
	UserID    uint  `json:"u"`
	ProjectID uint  `json:"p"`
	Version   uint  `json:"v"`
	Expires   int64 `json:"e"`
}

// UnsubscribeToken подписывает ограниченное разрешение только на отключение почты.
func UnsubscribeToken(key []byte, userID, projectID, version uint) (string, error) {
	if len(key) < 32 {
		return "", errors.New("email signing key unavailable")
	}
	data, err := json.Marshal(unsubscribeClaims{userID, projectID, version, time.Now().Add(90 * 24 * time.Hour).Unix()})
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(data)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("email-unsubscribe:" + body))
	return body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// Unsubscribe проверяет подпись и актуальный адрес; открытие страницы никогда не вызывает эту функцию.
func Unsubscribe(transaction *gorm.DB, key []byte, token, scope string) error {
	if len(key) < 32 || len(token) > 1024 {
		return ErrInvalidToken
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return ErrInvalidToken
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ErrInvalidToken
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("email-unsubscribe:" + parts[0]))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return ErrInvalidToken
	}
	data, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return ErrInvalidToken
	}
	var claims unsubscribeClaims
	if json.Unmarshal(data, &claims) != nil || claims.Expires < time.Now().Unix() || claims.UserID == 0 || claims.ProjectID == 0 {
		return ErrInvalidToken
	}
	var profile storage.NotificationProfile
	if err := transaction.First(&profile, "user_id = ?", claims.UserID).Error; err != nil {
		return ErrInvalidToken
	}
	if profile.Email == "" || profile.EmailVersion != claims.Version {
		return ErrInvalidToken
	}
	latest, err := LatestEvent(transaction)
	if err != nil {
		return err
	}
	switch scope {
	case "all":
		profile.Enabled = false
		profile.Revision++
		profile.AfterEventID = latest
		return transaction.Save(&profile).Error
	case "project":
		var rule storage.NotificationSubscription
		if err := transaction.Where("user_id = ? AND project_id = ?", claims.UserID, claims.ProjectID).Find(&rule).Error; err != nil {
			return err
		}
		// Удалённый проект не должен раскрывать сведения или создавать нарушающую FK запись.
		var count int64
		if err := transaction.Model(&storage.Project{}).Where("id = ?", claims.ProjectID).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return nil
		}
		rule.UserID, rule.ProjectID, rule.Mode = claims.UserID, claims.ProjectID, "off"
		rule.Revision++
		rule.AfterEventID = latest
		if rule.Events == nil {
			rule.Events = profile.Events
			rule.Environments = profile.Environments
		}
		return transaction.Save(&rule).Error
	default:
		return errors.New("invalid unsubscribe scope")
	}
}
