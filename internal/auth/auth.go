package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

type Service struct {
	DB     *gorm.DB
	Config *config.Config
}
type Claims struct {
	UserID    uint   `json:"uid"`
	Kind      string `json:"kind"`
	SessionID string `json:"sid"`
	jwt.RegisteredClaims
}
type Tokens struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token,omitempty"`
}

// Random возвращает криптографически случайную строку из 32 байт в hex-формате.
func Random() string {
	randomBytes := make([]byte, 32)
	if _, operationErr := rand.Read(randomBytes); operationErr != nil {
		panic(operationErr)
	}
	return hex.EncodeToString(randomBytes)
}

// Bootstrap создаёт первого администратора, читая пароль из окружения или генерируя его.
func (service *Service) Bootstrap() error {
	var userCount int64
	if operationErr := service.DB.Model(&storage.User{}).Count(&userCount).Error; operationErr != nil {
		return operationErr
	}
	if userCount > 0 {
		return nil
	}
	password := os.Getenv("ADMIN_PASSWORD")
	if password == "" && os.Getenv("ADMIN_PASSWORD_FILE") != "" {
		raw, operationErr := os.ReadFile(os.Getenv("ADMIN_PASSWORD_FILE"))
		if operationErr != nil {
			return operationErr
		}
		password = strings.TrimSpace(string(raw))
	}
	if password == "" {
		password = Random()[:24]
		slog.Warn("initial administrator password: save it now", "password", password)
	}
	return service.CreateUser("admin", password, "admin")
}

// CreateUser проверяет роль и пароль, затем сохраняет пользователя с bcrypt-хешем.
func (service *Service) CreateUser(name, password, role string) error {
	if len(password) < 12 || name == "" {
		return errors.New("username required; password must be at least 12 characters")
	}
	if role != "admin" && role != "operator" && role != "viewer" {
		return errors.New("invalid role")
	}
	passwordHash, operationErr := bcrypt.GenerateFromPassword([]byte(password), 12)
	if operationErr != nil {
		return operationErr
	}
	return service.DB.Create(&storage.User{Username: name, PasswordHash: string(passwordHash), Role: role}).Error
}

// Issue создаёт сессию и выдаёт связанную с ней пару JWT.
func (service *Service) Issue(userID uint) (Tokens, error) {
	id := Random()
	session := storage.Session{ID: id, UserID: userID, ExpiresAt: time.Now().Add(service.Config.Server.RefreshTTL)}
	if operationErr := service.DB.Create(&session).Error; operationErr != nil {
		return Tokens{}, operationErr
	}
	return service.sign(userID, id)
}

// sign подписывает access- и refresh-токены с разными сроками жизни.
func (service *Service) sign(userID uint, sessionID string) (Tokens, error) {
	out := Tokens{}
	for _, tokenKind := range []string{"access", "refresh"} {
		ttl := service.Config.Server.AccessTTL
		if tokenKind == "refresh" {
			ttl = service.Config.Server.RefreshTTL
		}
		claims := Claims{UserID: userID, Kind: tokenKind, SessionID: sessionID, RegisteredClaims: jwt.RegisteredClaims{ID: Random(), Issuer: "gitea-builder", IssuedAt: jwt.NewNumericDate(time.Now()), ExpiresAt: jwt.NewNumericDate(time.Now().Add(ttl))}}
		signedToken, operationErr := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(service.Config.Server.JWTSecret))
		if operationErr != nil {
			return out, operationErr
		}
		if tokenKind == "access" {
			out.Access = signedToken
		} else {
			out.Refresh = signedToken
		}
	}
	return out, nil
}

// Parse проверяет подпись, тип JWT и действительность связанной сессии.
func (service *Service) Parse(raw, kind string) (*Claims, error) {
	claims := new(Claims)
	_, operationErr := jwt.ParseWithClaims(raw, claims, func(token *jwt.Token) (any, error) { return []byte(service.Config.Server.JWTSecret), nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("gitea-builder"), jwt.WithExpirationRequired())
	if operationErr != nil || claims.Kind != kind {
		return nil, errors.New("invalid token")
	}
	var session storage.Session
	if operationErr = service.DB.First(&session, "id = ? AND revoked = ? AND expires_at > ?", claims.SessionID, false, time.Now()).Error; operationErr != nil || session.UserID != claims.UserID {
		return nil, errors.New("session revoked")
	}
	return claims, nil
}

// Rotate однократно отзывает прежнюю сессию и выдаёт новую пару токенов.
func (service *Service) Rotate(claims *Claims) (Tokens, error) {
	result := service.DB.Model(&storage.Session{}).Where("id = ? AND revoked = ?", claims.SessionID, false).Update("revoked", true)
	if result.Error != nil || result.RowsAffected != 1 {
		return Tokens{}, errors.New("refresh already used")
	}
	return service.Issue(claims.UserID)
}
