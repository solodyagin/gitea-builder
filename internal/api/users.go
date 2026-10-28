package api

import (
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

type userInput struct {
	ZitadelSubject       string `json:"zitadel_subject"`
	Username             string `json:"username"`
	Password             string `json:"password"`
	Role                 string `json:"role"`
	CanCreateProjects    bool   `json:"can_create_projects"`
	CanStopSharedBuilds  bool   `json:"can_stop_shared_builds"`
	CanCancelSharedTasks bool   `json:"can_cancel_shared_tasks"`
}

// users возвращает список пользователей без хешей паролей.
func (serverAPI *API) users(requestContext *gin.Context) {
	var users []storage.User
	if err := serverAPI.DB.Order("username").Find(&users).Error; err != nil {
		dbError(requestContext, err)
		return
	}
	requestContext.JSON(200, gin.H{"items": users})
}

// createUser создаёт пользователя через общий обработчик сохранения.
func (serverAPI *API) createUser(requestContext *gin.Context) {
	serverAPI.saveUser(requestContext, true)
}

// updateUser обновляет пользователя через общий обработчик сохранения.
func (serverAPI *API) updateUser(requestContext *gin.Context) {
	serverAPI.saveUser(requestContext, false)
}

// saveUser сохраняет пользователя, защищает последнего администратора и отзывает сессии при изменении.
func (serverAPI *API) saveUser(requestContext *gin.Context, create bool) {
	var input userInput
	var fields map[string]json.RawMessage
	if requestContext.ShouldBindJSON(&fields) != nil {
		fail(requestContext, 400, "invalid user")
		return
	}
	auditFields(requestContext, fields)
	raw, _ := json.Marshal(fields)
	if json.Unmarshal(raw, &input) != nil {
		fail(requestContext, 400, "invalid user")
		return
	}
	input.Username = strings.TrimSpace(input.Username)
	if input.Role == "" {
		input.Role = "viewer"
	}
	if input.Role != "admin" && input.Role != "viewer" && input.Role != "operator" {
		fail(requestContext, 400, "invalid role")
		return
	}
	if create && (len(input.Username) < 1 || len(input.Username) > 100) {
		fail(requestContext, 400, "username must contain 1–100 characters")
		return
	}
	if len(input.ZitadelSubject) > 255 || strings.TrimSpace(input.ZitadelSubject) != input.ZitadelSubject {
		fail(requestContext, 400, "invalid Zitadel subject")
		return
	}
	var hash []byte
	if (create && input.ZitadelSubject == "") || input.Password != "" {
		if len(input.Password) < 12 || len(input.Password) > 72 {
			fail(requestContext, 400, "password must contain 12–72 bytes")
			return
		}
		var err error
		hash, err = bcrypt.GenerateFromPassword([]byte(input.Password), 12)
		if err != nil {
			fail(requestContext, 400, "invalid password")
			return
		}
	}
	var userID uint
	if !create {
		var ok bool
		userID, ok = id(requestContext, "id")
		if !ok {
			return
		}
	}
	serverAPI.usersMu.Lock()
	defer serverAPI.usersMu.Unlock()
	var user storage.User
	forbidden := errors.New("last administrator cannot be demoted")
	bindingUnavailable := errors.New("configure Zitadel before linking users")
	err := serverAPI.DB.Transaction(func(transaction *gorm.DB) error {
		// Recheck the caller after acquiring the lock: another administrator may have demoted them.
		var caller storage.User
		if err := transaction.First(&caller, currentUser(requestContext).ID).Error; err != nil {
			return err
		}
		if caller.Role != "admin" {
			return forbidden
		}
		if !create {
			if err := transaction.First(&user, userID).Error; err != nil {
				return err
			}
			if _, present := fields["role"]; !present {
				input.Role = user.Role
			}
			if user.Role == "admin" && input.Role != "admin" {
				var count int64
				if err := transaction.Model(&storage.User{}).Where("role = ?", "admin").Count(&count).Error; err != nil {
					return err
				}
				if count <= 1 {
					return forbidden
				}
			}
		} else {
			user.Username = input.Username
		}
		if _, present := fields["zitadel_subject"]; create || present {
			if input.ZitadelSubject == "" {
				user.ZitadelIssuer = ""
			} else if input.ZitadelSubject != user.ZitadelSubject || user.ZitadelIssuer == "" {
				if !serverAPI.Config.Zitadel.Enabled {
					return bindingUnavailable
				}
				user.ZitadelIssuer = serverAPI.Config.Zitadel.Issuer
			}
			user.ZitadelSubject = input.ZitadelSubject
		}
		user.Role = input.Role
		if _, present := fields["can_create_projects"]; create || present {
			user.CanCreateProjects = input.CanCreateProjects
		}
		if _, present := fields["can_stop_shared_builds"]; create || present {
			user.CanStopSharedBuilds = input.CanStopSharedBuilds
		}
		if _, present := fields["can_cancel_shared_tasks"]; create || present {
			user.CanCancelSharedTasks = input.CanCancelSharedTasks
		}
		if hash != nil {
			user.PasswordHash = string(hash)
		}
		if err := transaction.Save(&user).Error; err != nil {
			return err
		}
		if !create {
			return transaction.Model(&storage.Session{}).Where("user_id = ?", user.ID).Update("revoked", true).Error
		}
		return nil
	})
	if errors.Is(err, bindingUnavailable) {
		fail(requestContext, 400, err.Error())
		return
	}
	if errors.Is(err, forbidden) {
		fail(requestContext, 409, err.Error())
		return
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		dbError(requestContext, err)
		return
	}
	if err != nil {
		fail(requestContext, 409, "user could not be saved (check unique username and Zitadel identity)")
		return
	}
	code := 200
	if create {
		code = 201
	}
	requestContext.Set("audit_resource_id", user.ID)
	requestContext.JSON(code, user)
}

// deleteUser удаляет чужую учётную запись и сессии, атомарно передавая личные проекты выбранному владельцу.
func (serverAPI *API) deleteUser(requestContext *gin.Context) {
	userID, ok := id(requestContext, "id")
	if !ok {
		return
	}
	if userID == currentUser(requestContext).ID {
		fail(requestContext, 403, "cannot delete yourself")
		return
	}
	var input struct {
		TransferOwnerID *uint `json:"transfer_owner_id"`
	}
	// Пустое тело допустимо для пользователя без проектов; остальные тела разбираем строго.
	decoder := json.NewDecoder(requestContext.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil && !errors.Is(err, io.EOF) {
		fail(requestContext, 400, "invalid user deletion request")
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		fail(requestContext, 400, "invalid user deletion request")
		return
	}
	if input.TransferOwnerID != nil {
		if *input.TransferOwnerID == 0 || *input.TransferOwnerID == userID {
			fail(requestContext, 400, "invalid transfer owner")
			return
		}
		auditFields(requestContext, map[string]json.RawMessage{"transfer_owner_id": nil})
	}
	serverAPI.usersMu.Lock()
	defer serverAPI.usersMu.Unlock()
	// Порядок usersMu → serversMu исключает перезапись владельца параллельным сохранением проекта.
	serverAPI.serversMu.Lock()
	defer serverAPI.serversMu.Unlock()
	forbidden := errors.New("administrator access required")
	ownerRequired := errors.New("select a new owner for personal projects")
	invalidOwner := errors.New("invalid transfer owner")
	var transferred int64
	err := serverAPI.DB.WithContext(requestContext.Request.Context()).Transaction(func(transaction *gorm.DB) error {
		var caller storage.User
		if err := transaction.First(&caller, currentUser(requestContext).ID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return forbidden
			}
			return err
		}
		if caller.Role != "admin" {
			return forbidden
		}
		var user storage.User
		if err := transaction.First(&user, userID).Error; err != nil {
			return err
		}
		if input.TransferOwnerID != nil {
			var owner storage.User
			if err := transaction.First(&owner, *input.TransferOwnerID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return invalidOwner
				}
				return err
			}
		}
		var projectCount int64
		if err := transaction.Model(&storage.Project{}).Where("owner_id = ?", userID).Count(&projectCount).Error; err != nil {
			return err
		}
		if projectCount > 0 {
			if input.TransferOwnerID == nil {
				return ownerRequired
			}
			result := transaction.Model(&storage.Project{}).Where("owner_id = ?", userID).Update("owner_id", *input.TransferOwnerID)
			if result.Error != nil {
				return result.Error
			}
			transferred = result.RowsAffected
		}
		if err := transaction.Where("user_id = ?", userID).Delete(&storage.Session{}).Error; err != nil {
			return err
		}
		return transaction.Delete(&user).Error
	})
	switch {
	case errors.Is(err, forbidden):
		fail(requestContext, 403, err.Error())
	case errors.Is(err, ownerRequired):
		fail(requestContext, 409, err.Error())
	case errors.Is(err, invalidOwner):
		fail(requestContext, 400, err.Error())
	case err != nil:
		dbError(requestContext, err)
	default:
		if input.TransferOwnerID != nil {
			requestContext.Set("audit_count", int(transferred))
		}
		requestContext.Status(204)
	}
}
