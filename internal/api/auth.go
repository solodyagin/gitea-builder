package api

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"gitea-builder/internal/auth"
	"gitea-builder/internal/storage"
)

func (a *API) cookie(c *gin.Context, value string, age int) {
	http.SetCookie(c.Writer, &http.Cookie{Name: "gb_refresh", Value: value, Path: "/api/auth", MaxAge: age, HttpOnly: true, Secure: a.Config.Server.SecureCookie, SameSite: http.SameSiteStrictMode})
}

func (a *API) tokens(c *gin.Context, t auth.Tokens) {
	a.cookie(c, t.Refresh, int(a.Config.Server.RefreshTTL/time.Second))
	t.Refresh = ""
	c.Header("Cache-Control", "no-store")
	c.JSON(200, t)
}

func (a *API) login(c *gin.Context) {
	var in struct{ Username, Password string }
	if c.ShouldBindJSON(&in) != nil {
		fail(c, 400, "invalid body")
		return
	}
	var u storage.User
	e := a.DB.Where("username = ?", in.Username).First(&u).Error
	if e != nil || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(in.Password)) != nil {
		fail(c, 401, "invalid credentials")
		return
	}
	t, e := a.Auth.Issue(u.ID)
	if e != nil {
		dbError(c, e)
		return
	}
	a.tokens(c, t)
}

func (a *API) refresh(c *gin.Context) {
	raw, _ := c.Cookie("gb_refresh")
	cl, e := a.Auth.Parse(raw, "refresh")
	if e != nil {
		fail(c, 401, "invalid refresh token")
		return
	}
	t, e := a.Auth.Rotate(cl)
	if e != nil {
		fail(c, 401, "refresh rejected")
		return
	}
	a.tokens(c, t)
}

func (a *API) logout(c *gin.Context) {
	cl := c.MustGet("claims").(*auth.Claims)
	if e := a.DB.Model(&storage.Session{}).Where("id = ?", cl.SessionID).Update("revoked", true).Error; e != nil {
		dbError(c, e)
		return
	}
	a.cookie(c, "", -1)
	c.Status(204)
}

func (a *API) password(c *gin.Context) {
	var in struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if c.ShouldBindJSON(&in) != nil || len(in.New) < 12 {
		fail(c, 400, "new password must be at least 12 characters")
		return
	}
	u := c.MustGet("user").(storage.User)
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(in.Current)) != nil {
		fail(c, 403, "incorrect current password")
		return
	}
	h, e := bcrypt.GenerateFromPassword([]byte(in.New), 12)
	if e != nil {
		fail(c, 400, e.Error())
		return
	}
	e = a.DB.Transaction(func(tx *gorm.DB) error {
		if e := tx.Model(&u).Update("password_hash", string(h)).Error; e != nil {
			return e
		}
		return tx.Model(&storage.Session{}).Where("user_id = ?", u.ID).Update("revoked", true).Error
	})
	if e != nil {
		dbError(c, e)
		return
	}
	a.cookie(c, "", -1)
	c.Status(204)
}
