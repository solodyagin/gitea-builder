package api

import (
	"errors"

	"github.com/gin-gonic/gin"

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
	if serverAPI.DB.Where("zitadel_issuer = ? AND zitadel_subject = ?", result.Issuer, result.Subject).First(&user).Error != nil {
		serverAPI.logAuthEvent(requestContext, "auth.login", "failure", "zitadel", storage.User{})
		fail(requestContext, 403, "Zitadel account is not linked; contact an administrator")
		return
	}
	tokens, err := serverAPI.Auth.Issue(user.ID)
	if err != nil {
		serverAPI.logAuthEvent(requestContext, "auth.login", "failure", "zitadel", user)
		dbError(requestContext, err)
		return
	}
	serverAPI.tokens(requestContext, tokens)
	serverAPI.logAuthEvent(requestContext, "auth.login", "success", "zitadel", user)
}
