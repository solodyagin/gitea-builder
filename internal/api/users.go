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
	forbidden := errors.New("last local administrator cannot be demoted or linked")
	callerForbidden := errors.New("administrator access required")
	bindingUnavailable := errors.New("configure Zitadel before linking users")
	managed := errors.New("Zitadel controls this account: local password and permission changes are forbidden")
	conversion := errors.New("unlinking Zitadel requires a new password and explicit local role")
	err := storage.UserTransaction(serverAPI.DB.WithContext(requestContext.Request.Context()), func(transaction *gorm.DB) error {
		// Recheck the caller after acquiring the lock: another administrator may have demoted them.
		caller, err := transactionUser(requestContext, transaction)
		if err != nil || caller.Role != "admin" {
			return callerForbidden
		}
		if !create {
			if err := transaction.First(&user, userID).Error; err != nil {
				return err
			}
			if _, present := fields["role"]; !present {
				input.Role = user.Role
			}

		} else {
			user.Username = input.Username
		}
		previous := user
		_, bindingPresent := fields["zitadel_subject"]
		unlinking := !create && user.ZitadelSubject != "" && bindingPresent && input.ZitadelSubject == ""
		linking := input.ZitadelSubject != "" && (create || bindingPresent) && (input.ZitadelSubject != user.ZitadelSubject || user.ZitadelIssuer == "")
		if unlinking {
			if _, present := fields["role"]; !present || hash == nil {
				return conversion
			}
			if err := storage.DisableIdentity(transaction, user); err != nil {
				return err
			}
			user.ZitadelSubject, user.ZitadelIssuer = "", ""
		} else if linking {
			if !serverAPI.Config.Zitadel.Enabled {
				return bindingUnavailable
			}
			if input.Password != "" {
				return managed
			}
			if err := storage.DisableIdentity(transaction, user); err != nil {
				return err
			}
			user.ZitadelSubject, user.ZitadelIssuer = input.ZitadelSubject, serverAPI.Config.Zitadel.Issuer
			if err := transaction.Where("issuer = ? AND subject = ?", user.ZitadelIssuer, user.ZitadelSubject).Delete(&storage.DisabledZitadelIdentity{}).Error; err != nil {
				return err
			}
		}
		if user.ZitadelSubject != "" {
			if !linking {
				if input.Password != "" {
					return managed
				}
				if _, present := fields["role"]; present && input.Role != user.Role {
					return managed
				}
				if _, present := fields["can_create_projects"]; present && input.CanCreateProjects != user.CanCreateProjects {
					return managed
				}
				if _, present := fields["can_stop_shared_builds"]; present && input.CanStopSharedBuilds != user.CanStopSharedBuilds {
					return managed
				}
				if _, present := fields["can_cancel_shared_tasks"]; present && input.CanCancelSharedTasks != user.CanCancelSharedTasks {
					return managed
				}
			} else {
				user.Role = "viewer"
				user.CanCreateProjects, user.CanStopSharedBuilds, user.CanCancelSharedTasks = false, false, false
			}
			user.PasswordHash = ""
		} else {
			user.Role = input.Role
			if _, present := fields["can_create_projects"]; create || present || unlinking {
				user.CanCreateProjects = input.CanCreateProjects
			}
			if _, present := fields["can_stop_shared_builds"]; create || present || unlinking {
				user.CanStopSharedBuilds = input.CanStopSharedBuilds
			}
			if _, present := fields["can_cancel_shared_tasks"]; create || present || unlinking {
				user.CanCancelSharedTasks = input.CanCancelSharedTasks
			}
			if hash != nil {
				user.PasswordHash = string(hash)
			}
		}
		if previous.Role == "admin" && previous.ZitadelSubject == "" && previous.PasswordHash != "" && (user.Role != "admin" || user.ZitadelSubject != "") {
			count, err := storage.LocalAdminCount(transaction)
			if err != nil {
				return err
			}
			if count <= 1 {
				return forbidden
			}
		}

		if err := transaction.Save(&user).Error; err != nil {
			return err
		}
		if !create {
			return transaction.Model(&storage.Session{}).Where("user_id = ?", user.ID).Update("revoked", true).Error
		}
		return nil
	})
	if errors.Is(err, callerForbidden) {
		fail(requestContext, 403, callerForbidden.Error())
		return
	}
	if errors.Is(err, bindingUnavailable) || errors.Is(err, managed) || errors.Is(err, conversion) {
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
	lastLocal := errors.New("last local administrator cannot be deleted")
	var transferred int64
	err := storage.UserTransaction(serverAPI.DB.WithContext(requestContext.Request.Context()), func(transaction *gorm.DB) error {
		caller, err := transactionUser(requestContext, transaction)
		if err != nil {
			return forbidden
		}

		if caller.Role != "admin" {
			return forbidden
		}
		var user storage.User
		if err := transaction.First(&user, userID).Error; err != nil {
			return err
		}
		if user.Role == "admin" && user.ZitadelSubject == "" && user.PasswordHash != "" {
			count, err := storage.LocalAdminCount(transaction)
			if err != nil {
				return err
			}
			if count <= 1 {
				return lastLocal
			}
		}
		if err := storage.DisableIdentity(transaction, user); err != nil {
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
	case errors.Is(err, lastLocal):
		fail(requestContext, 409, err.Error())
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
