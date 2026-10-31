package storage

import "time"

// BuildCache связывает проект с постоянным Docker-томом; запись переживает удаление проекта.
type BuildCache struct {
	ProjectID  uint      `gorm:"primaryKey;autoIncrement:false"`
	VolumeName string    `gorm:"not null;uniqueIndex"`
	LastUsedAt time.Time `gorm:"not null"`
}
