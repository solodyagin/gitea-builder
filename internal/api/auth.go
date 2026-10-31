package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"gitea-builder/internal/auth"
	"gitea-builder/internal/storage"
)

// cookie устанавливает защищённую cookie refresh-токена с заданным сроком жизни.
func (serverAPI *API) cookie(requestContext *gin.Context, value string, age int) {
	http.SetCookie(requestContext.Writer, &http.Cookie{Name: "gb_refresh", Value: value, Path: "/api/auth", MaxAge: age, HttpOnly: true, Secure: serverAPI.Config.Server.SecureCookie, SameSite: http.SameSiteStrictMode})
}

// tokens отдаёт access-токен в JSON, а refresh-токен — только в HttpOnly cookie.
func (serverAPI *API) tokens(requestContext *gin.Context, tokens auth.Tokens) {
	serverAPI.cookie(requestContext, tokens.Refresh, int(serverAPI.Config.Server.RefreshTTL/time.Second))
	tokens.Refresh = ""
	requestContext.Header("Cache-Control", "no-store")
	requestContext.JSON(200, tokens)
}

// logAuthEvent сохраняет результат в журнале и БД без секретов; ошибка аудита не меняет результат авторизации.
func (serverAPI *API) logAuthEvent(requestContext *gin.Context, event, outcome, method string, user storage.User) {
	attributes := []any{"event", event, "outcome", outcome, "request_id", requestContext.Writer.Header().Get("X-Request-ID"), "ip", requestContext.ClientIP()}
	if method != "" {
		attributes = append(attributes, "auth_method", method)
	}
	if user.ID != 0 {
		attributes = append(attributes, "user_id", user.ID)
	}
	if user.Username != "" {
		attributes = append(attributes, "username", user.Username)
	}
	level := slog.LevelInfo
	if outcome == "failure" {
		level = slog.LevelWarn
	}
	slog.Log(requestContext.Request.Context(), level, "user authentication", attributes...)
	// Запись аудита должна завершиться и при разрыве соединения клиентом.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(requestContext.Request.Context()), 2*time.Second)
	defer cancel()
	record := storage.AuthEvent{Event: event, Outcome: outcome, AuthMethod: method, Username: user.Username, IP: requestContext.ClientIP(), RequestID: requestContext.Writer.Header().Get("X-Request-ID")}
	if user.ID != 0 {
		record.UserID = &user.ID
	}
	if err := serverAPI.DB.WithContext(ctx).Create(&record).Error; err != nil {
		slog.ErrorContext(ctx, "authentication audit persistence failed", "request_id", record.RequestID)
	}
}

// login проверяет пароль, создаёт сессию и записывает результат входа без секретов.
func (serverAPI *API) login(requestContext *gin.Context) {
	var input struct{ Username, Password string }
	if requestContext.ShouldBindJSON(&input) != nil {
		serverAPI.logAuthEvent(requestContext, "auth.login", "failure", "password", storage.User{})
		fail(requestContext, 400, "invalid body")
		return
	}
	var user storage.User
	var tokens auth.Tokens
	invalid := errors.New("invalid credentials")
	err := storage.UserTransaction(serverAPI.DB.WithContext(requestContext.Request.Context()), func(transaction *gorm.DB) error {
		err := transaction.Where("username = ?", input.Username).First(&user).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return invalid
		}
		if err != nil {
			return err
		}
		if user.ZitadelSubject != "" || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(input.Password)) != nil {
			return invalid
		}
		service := &auth.Service{DB: transaction, Config: serverAPI.Config}
		tokens, err = service.Issue(user.ID)
		return err
	})
	if err != nil {
		serverAPI.logAuthEvent(requestContext, "auth.login", "failure", "password", storage.User{Username: input.Username})
		if errors.Is(err, invalid) {
			fail(requestContext, 401, invalid.Error())
		} else {
			dbError(requestContext, err)
		}
		return
	}
	serverAPI.tokens(requestContext, tokens)
	serverAPI.logAuthEvent(requestContext, "auth.login", "success", "password", user)
}

// refresh заменяет использованный refresh-токен новой парой токенов.
func (serverAPI *API) refresh(requestContext *gin.Context) {
	raw, _ := requestContext.Cookie("gb_refresh")
	var tokens auth.Tokens
	err := storage.UserTransaction(serverAPI.DB.WithContext(requestContext.Request.Context()), func(transaction *gorm.DB) error {
		service := &auth.Service{DB: transaction, Config: serverAPI.Config}
		claims, err := service.Parse(raw, "refresh")
		if err != nil {
			return err
		}
		tokens, err = service.Rotate(claims)
		return err
	})
	if err != nil {
		fail(requestContext, 401, "refresh rejected")
		return
	}
	serverAPI.tokens(requestContext, tokens)
}

// logout отзывает текущую сессию, удаляет refresh-cookie и записывает результат выхода.
func (serverAPI *API) logout(requestContext *gin.Context) {
	claims := requestContext.MustGet("claims").(*auth.Claims)
	user := requestContext.MustGet("user").(storage.User)
	if err := serverAPI.DB.Model(&storage.Session{}).Where("id = ?", claims.SessionID).Update("revoked", true).Error; err != nil {
		serverAPI.logAuthEvent(requestContext, "auth.logout", "failure", "", user)
		dbError(requestContext, err)
		return
	}
	serverAPI.cookie(requestContext, "", -1)
	requestContext.Status(204)
	serverAPI.logAuthEvent(requestContext, "auth.logout", "success", "", user)
}

// password меняет пароль и отзывает все сессии пользователя в одной транзакции.
func (serverAPI *API) password(requestContext *gin.Context) {
	var input struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if requestContext.ShouldBindJSON(&input) != nil || len(input.New) < 12 {
		fail(requestContext, 400, "new password must be at least 12 characters")
		return
	}
	if len(input.New) > 72 {
		fail(requestContext, 400, "password must contain 12–72 bytes")
		return
	}
	forbidden := errors.New("password change is unavailable or current password is incorrect")
	err := storage.UserTransaction(serverAPI.DB.WithContext(requestContext.Request.Context()), func(transaction *gorm.DB) error {
		user, err := transactionUser(requestContext, transaction)
		if err != nil {
			return forbidden
		}
		if user.ZitadelSubject != "" || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(input.Current)) != nil {
			return forbidden
		}
		passwordHash, err := bcrypt.GenerateFromPassword([]byte(input.New), 12)
		if err != nil {
			return err
		}
		if err := transaction.Model(&user).Update("password_hash", string(passwordHash)).Error; err != nil {
			return err
		}
		return transaction.Model(&storage.Session{}).Where("user_id = ?", user.ID).Update("revoked", true).Error
	})
	if err != nil {
		if errors.Is(err, forbidden) {
			fail(requestContext, 403, forbidden.Error())
		} else {
			dbError(requestContext, err)
		}
		return
	}
	serverAPI.cookie(requestContext, "", -1)
	requestContext.Status(204)
}
