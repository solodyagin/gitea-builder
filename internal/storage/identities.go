package storage

import (
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DisabledZitadelIdentity запрещает повторное автосоздание после отвязки или удаления.
type DisabledZitadelIdentity struct {
	Issuer  string `gorm:"primaryKey"`
	Subject string `gorm:"primaryKey"`
}

// UserTransaction сериализует изменения учётных записей и выдачу сессий между экземплярами сервера.
func UserTransaction(db *gorm.DB, operation func(*gorm.DB) error) error {
	return db.Transaction(func(transaction *gorm.DB) error {
		// UPDATE получает блокировку до чтений, включая SQLite с отложенными транзакциями.
		locked := transaction.Exec("UPDATE user_identity_lock SET id = id WHERE id = 1")
		if locked.Error != nil {
			return locked.Error
		}
		if locked.RowsAffected != 1 {
			return errors.New("user identity lock is missing")
		}
		return operation(transaction)
	})
}

// LocalAdminCount считает администраторов, способных войти без Zitadel.
func LocalAdminCount(db *gorm.DB) (int64, error) {
	var count int64
	err := db.Model(&User{}).Where("role = ? AND zitadel_subject = '' AND password_hash <> ''", "admin").Count(&count).Error
	return count, err
}

// DisableIdentity запоминает внешнюю идентичность без секретов; повторный запрет идемпотентен.
func DisableIdentity(db *gorm.DB, user User) error {
	if user.ZitadelSubject == "" {
		return nil
	}
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&DisabledZitadelIdentity{Issuer: user.ZitadelIssuer, Subject: user.ZitadelSubject}).Error
}
