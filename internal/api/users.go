package api

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

type userInput struct {
	Username             string `json:"username"`
	Password             string `json:"password"`
	Role                 string `json:"role"`
	CanCreateProjects    bool   `json:"can_create_projects"`
	CanStopSharedBuilds  bool   `json:"can_stop_shared_builds"`
	CanCancelSharedTasks bool   `json:"can_cancel_shared_tasks"`
}

func (a *API) users(c *gin.Context) {
	var users []storage.User
	if err := a.DB.Order("username").Find(&users).Error; err != nil {
		dbError(c, err)
		return
	}
	c.JSON(200, gin.H{"items": users})
}
func (a *API) createUser(c *gin.Context) { a.saveUser(c, true) }
func (a *API) updateUser(c *gin.Context) { a.saveUser(c, false) }
func (a *API) saveUser(c *gin.Context, create bool) {
	var in userInput
	var fields map[string]json.RawMessage
	if c.ShouldBindJSON(&fields) != nil {
		fail(c, 400, "invalid user")
		return
	}
	raw, _ := json.Marshal(fields)
	if json.Unmarshal(raw, &in) != nil {
		fail(c, 400, "invalid user")
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	if in.Role == "" {
		in.Role = "viewer"
	}
	if in.Role != "admin" && in.Role != "viewer" && in.Role != "operator" {
		fail(c, 400, "invalid role")
		return
	}
	if create && (len(in.Username) < 1 || len(in.Username) > 100) {
		fail(c, 400, "username must contain 1–100 characters")
		return
	}
	var hash []byte
	if create || in.Password != "" {
		if len(in.Password) < 12 || len(in.Password) > 72 {
			fail(c, 400, "password must contain 12–72 bytes")
			return
		}
		var err error
		hash, err = bcrypt.GenerateFromPassword([]byte(in.Password), 12)
		if err != nil {
			fail(c, 400, "invalid password")
			return
		}
	}
	var uid uint
	if !create {
		var ok bool
		uid, ok = id(c, "id")
		if !ok {
			return
		}
	}
	a.usersMu.Lock()
	defer a.usersMu.Unlock()
	var u storage.User
	forbidden := errors.New("last administrator cannot be demoted")
	err := a.DB.Transaction(func(tx *gorm.DB) error {
		// Recheck the caller after acquiring the lock: another administrator may have demoted them.
		var caller storage.User
		if err := tx.First(&caller, currentUser(c).ID).Error; err != nil {
			return err
		}
		if caller.Role != "admin" {
			return forbidden
		}
		if !create {
			if err := tx.First(&u, uid).Error; err != nil {
				return err
			}
			if _, present := fields["role"]; !present {
				in.Role = u.Role
			}
			if u.Role == "admin" && in.Role != "admin" {
				var count int64
				if err := tx.Model(&storage.User{}).Where("role = ?", "admin").Count(&count).Error; err != nil {
					return err
				}
				if count <= 1 {
					return forbidden
				}
			}
		} else {
			u.Username = in.Username
		}
		u.Role = in.Role
		if _, present := fields["can_create_projects"]; create || present {
			u.CanCreateProjects = in.CanCreateProjects
		}
		if _, present := fields["can_stop_shared_builds"]; create || present {
			u.CanStopSharedBuilds = in.CanStopSharedBuilds
		}
		if _, present := fields["can_cancel_shared_tasks"]; create || present {
			u.CanCancelSharedTasks = in.CanCancelSharedTasks
		}
		if hash != nil {
			u.PasswordHash = string(hash)
		}
		if err := tx.Save(&u).Error; err != nil {
			return err
		}
		if !create {
			return tx.Model(&storage.Session{}).Where("user_id = ?", u.ID).Update("revoked", true).Error
		}
		return nil
	})
	if errors.Is(err, forbidden) {
		fail(c, 409, err.Error())
		return
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		dbError(c, err)
		return
	}
	if err != nil {
		fail(c, 409, "user could not be saved (check unique username)")
		return
	}
	code := 200
	if create {
		code = 201
	}
	c.JSON(code, u)
}
