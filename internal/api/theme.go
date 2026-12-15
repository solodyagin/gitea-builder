package api

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

// saveTheme сохраняет только тему текущего пользователя, включая внешние учётные записи.
func (serverAPI *API) saveTheme(requestContext *gin.Context) {
	var input struct {
		Theme *string `json:"theme"`
	}
	if requestContext.ShouldBindJSON(&input) != nil || input.Theme == nil || (*input.Theme != "light" && *input.Theme != "dark") {
		fail(requestContext, 400, "invalid theme")
		return
	}
	err := storage.UserTransaction(serverAPI.DB.WithContext(requestContext.Request.Context()), func(transaction *gorm.DB) error {
		user, err := transactionUser(requestContext, transaction)
		if err != nil {
			return err
		}
		return transaction.Model(&storage.User{}).Where("id = ?", user.ID).Update("theme", *input.Theme).Error
	})
	if err != nil {
		dbError(requestContext, err)
		return
	}
	requestContext.JSON(200, gin.H{"theme": *input.Theme})
}
