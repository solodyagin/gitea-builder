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

func Random() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}

func (s *Service) Bootstrap() error {
	var n int64
	if e := s.DB.Model(&storage.User{}).Count(&n).Error; e != nil {
		return e
	}
	if n > 0 {
		return nil
	}
	p := os.Getenv("ADMIN_PASSWORD")
	if p == "" && os.Getenv("ADMIN_PASSWORD_FILE") != "" {
		raw, e := os.ReadFile(os.Getenv("ADMIN_PASSWORD_FILE"))
		if e != nil {
			return e
		}
		p = strings.TrimSpace(string(raw))
	}
	if p == "" {
		p = Random()[:24]
		slog.Warn("initial administrator password: save it now", "password", p)
	}
	return s.CreateUser("admin", p, "admin")
}

func (s *Service) CreateUser(name, password, role string) error {
	if len(password) < 12 || name == "" {
		return errors.New("username required; password must be at least 12 characters")
	}
	if role != "admin" && role != "operator" && role != "viewer" {
		return errors.New("invalid role")
	}
	h, e := bcrypt.GenerateFromPassword([]byte(password), 12)
	if e != nil {
		return e
	}
	return s.DB.Create(&storage.User{Username: name, PasswordHash: string(h), Role: role}).Error
}

func (s *Service) Issue(uid uint) (Tokens, error) {
	id := Random()
	sess := storage.Session{ID: id, UserID: uid, ExpiresAt: time.Now().Add(s.Config.Server.RefreshTTL)}
	if e := s.DB.Create(&sess).Error; e != nil {
		return Tokens{}, e
	}
	return s.sign(uid, id)
}

func (s *Service) sign(uid uint, sid string) (Tokens, error) {
	out := Tokens{}
	for _, k := range []string{"access", "refresh"} {
		ttl := s.Config.Server.AccessTTL
		if k == "refresh" {
			ttl = s.Config.Server.RefreshTTL
		}
		c := Claims{UserID: uid, Kind: k, SessionID: sid, RegisteredClaims: jwt.RegisteredClaims{ID: Random(), Issuer: "gitea-builder", IssuedAt: jwt.NewNumericDate(time.Now()), ExpiresAt: jwt.NewNumericDate(time.Now().Add(ttl))}}
		v, e := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte(s.Config.Server.JWTSecret))
		if e != nil {
			return out, e
		}
		if k == "access" {
			out.Access = v
		} else {
			out.Refresh = v
		}
	}
	return out, nil
}

func (s *Service) Parse(raw, kind string) (*Claims, error) {
	c := new(Claims)
	_, e := jwt.ParseWithClaims(raw, c, func(t *jwt.Token) (any, error) { return []byte(s.Config.Server.JWTSecret), nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("gitea-builder"), jwt.WithExpirationRequired())
	if e != nil || c.Kind != kind {
		return nil, errors.New("invalid token")
	}
	var session storage.Session
	if e = s.DB.First(&session, "id = ? AND revoked = ? AND expires_at > ?", c.SessionID, false, time.Now()).Error; e != nil || session.UserID != c.UserID {
		return nil, errors.New("session revoked")
	}
	return c, nil
}

func (s *Service) Rotate(c *Claims) (Tokens, error) {
	r := s.DB.Model(&storage.Session{}).Where("id = ? AND revoked = ?", c.SessionID, false).Update("revoked", true)
	if r.Error != nil || r.RowsAffected != 1 {
		return Tokens{}, errors.New("refresh already used")
	}
	return s.Issue(c.UserID)
}
