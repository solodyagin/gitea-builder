package api

import (
	"errors"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gitea-builder/internal/auth"
	"gitea-builder/internal/storage"
)

// authProviders сообщает интерфейсу, доступен ли вход через Zitadel.
func (serverAPI *API) authProviders(requestContext *gin.Context) {
	requestContext.Header("Cache-Control", "no-store")
	requestContext.JSON(200, gin.H{"zitadel": serverAPI.Config.Zitadel.Enabled})
}

// deviceStart начинает Device Flow, возвращая только публичный код и непрозрачный идентификатор попытки.
func (serverAPI *API) deviceStart(requestContext *gin.Context) {
	if !serverAPI.Config.Zitadel.Enabled {
		fail(requestContext, 404, "Zitadel login is disabled")
		return
	}
	authorization, err := serverAPI.DeviceFlow.Start(requestContext.Request.Context())
	if err != nil {
		serverAPI.logAuthEvent(requestContext, "auth.login", "failure", "zitadel", storage.User{})
		fail(requestContext, 502, "Zitadel is unavailable")
		return
	}
	requestContext.Header("Cache-Control", "no-store")
	requestContext.JSON(200, authorization)
}

// devicePoll выдаёт сессию для привязанной пары issuer и subject и журналирует результат входа без кодов и токенов.
func (serverAPI *API) devicePoll(requestContext *gin.Context) {
	if !serverAPI.Config.Zitadel.Enabled {
		fail(requestContext, 404, "Zitadel login is disabled")
		return
	}
	var input struct {
		FlowID string `json:"flow_id"`
	}
	if requestContext.ShouldBindJSON(&input) != nil || len(input.FlowID) != 64 {
		serverAPI.logAuthEvent(requestContext, "auth.login", "failure", "zitadel", storage.User{})
		fail(requestContext, 400, "invalid flow_id")
		return
	}
	result, err := serverAPI.DeviceFlow.Poll(requestContext.Request.Context(), input.FlowID)
	if err != nil {
		serverAPI.logAuthEvent(requestContext, "auth.login", "failure", "zitadel", storage.User{})
		code := 502
		switch {
		case errors.Is(err, auth.ErrDeviceDenied):
			code = 403
		case errors.Is(err, auth.ErrDeviceExpired):
			code = 410
		case errors.Is(err, auth.ErrDeviceUnknown):
			code = 404
		}
		fail(requestContext, code, err.Error())
		return
	}
	requestContext.Header("Cache-Control", "no-store")
	if result.Status != "authorized" {
		requestContext.JSON(200, result)
		return
	}
	// Сериализуем выдачу сессии с изменением привязки и отзывом сессий администратором.
	serverAPI.usersMu.Lock()
	defer serverAPI.usersMu.Unlock()
	var user storage.User
	var tokens auth.Tokens
	allowed := false
	err = storage.UserTransaction(serverAPI.DB.WithContext(requestContext.Request.Context()), func(transaction *gorm.DB) error {
		var err error
		user, allowed, err = serverAPI.provisionZitadel(requestContext, transaction, result)
		if err != nil || !allowed {
			return err
		}
		service := &auth.Service{DB: transaction, Config: serverAPI.Config}
		tokens, err = service.Issue(user.ID)
		return err
	})
	if err != nil {
		serverAPI.logAuthEvent(requestContext, "auth.login", "failure", "zitadel", storage.User{})
		dbError(requestContext, err)
		return
	}
	if !allowed {
		serverAPI.logAuthEvent(requestContext, "auth.login", "failure", "zitadel", storage.User{})
		fail(requestContext, 403, errZitadelAccess.Error())
		return
	}
	serverAPI.tokens(requestContext, tokens)
	serverAPI.logAuthEvent(requestContext, "auth.login", "success", "zitadel", user)
}
