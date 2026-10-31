package auth

import (
	"errors"

	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

var errLocalAdministratorRequired = errors.New("a local administrator is required: create an unlinked administrator with a password in the previous version before upgrading")

// CheckLocalAdministrator проверяет существующую БД до миграций; пустая БД будет инициализирована Bootstrap.
func CheckLocalAdministrator(db *gorm.DB) error {
	if !db.Migrator().HasTable(&storage.User{}) {
		return nil
	}
	var users int64
	if err := db.Model(&storage.User{}).Count(&users).Error; err != nil {
		return err
	}
	if users == 0 {
		return nil
	}
	query := db.Model(&storage.User{}).Where("role = ? AND password_hash <> ''", "admin")
	// До миграции 6 все записи были локальными.
	if db.Migrator().HasColumn(&storage.User{}, "ZitadelSubject") {
		query = query.Where("zitadel_subject = ''")
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return errLocalAdministratorRequired
	}
	return nil
}

// PrepareIdentities проверяет резервный локальный вход до одноразового удаления старых паролей и сессий Zitadel.
func (service *Service) PrepareIdentities() error {
	return storage.UserTransaction(service.DB, func(transaction *gorm.DB) error {
		count, err := storage.LocalAdminCount(transaction)
		if err != nil {
			return err
		}
		if count == 0 {
			return errLocalAdministratorRequired
		}
		var normalized bool
		if err := transaction.Raw("SELECT normalized FROM user_identity_lock WHERE id = 1").Scan(&normalized).Error; err != nil {
			return err
		}
		if normalized {
			return nil
		}
		if err := transaction.Model(&storage.Session{}).Where("user_id IN (?)", transaction.Model(&storage.User{}).Select("id").Where("zitadel_subject <> ''")).Update("revoked", true).Error; err != nil {
			return err
		}
		if err := transaction.Model(&storage.User{}).Where("zitadel_subject <> ''").Update("password_hash", "").Error; err != nil {
			return err
		}
		return transaction.Exec("UPDATE user_identity_lock SET normalized = ? WHERE id = 1", true).Error
	})
}
