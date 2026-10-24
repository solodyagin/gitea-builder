package storage

import "time"

// GiteaDelivery хранит результат последней попытки, позволяя продолжить доставку после рестарта без сохранения токена.
type GiteaDelivery struct {
	BuildID       uint `gorm:"primaryKey;autoIncrement:false"`
	Status        string
	RepoHash      string
	SettingsHash  string
	Succeeded     bool
	Attempts      int
	NextAttemptAt time.Time
}
