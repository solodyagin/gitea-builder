package storage

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// BuildArtifactManifest хранит неизменяемый снимок файлов исходной сборки независимо от способа деплоя.
type BuildArtifactManifest struct {
	BuildID   uint       `gorm:"primaryKey"`
	Artifacts []Artifact `gorm:"serializer:json"`
}

// BuildArtifacts возвращает сохранённый манифест, сериализуя первичное заполнение между экземплярами сервера.
// Вызывающий защищает файлы от очистки через AssetGuard либо активное задание; generate не обращается к БД.
func BuildArtifacts(ctx context.Context, db *gorm.DB, buildID uint, generate func() ([]Artifact, error)) ([]Artifact, error) {
	database := db.WithContext(ctx)
	var manifest BuildArtifactManifest
	err := database.First(&manifest, "build_id = ?", buildID).Error
	if err == nil {
		return manifest.Artifacts, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	err = database.Transaction(func(transaction *gorm.DB) error {
		// UPDATE до чтений получает блокировку строки в PostgreSQL и блокировку записи в SQLite.
		locked := transaction.Exec("UPDATE builds SET id = id WHERE id = ?", buildID)
		if locked.Error != nil {
			return locked.Error
		}
		if locked.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		if err := transaction.First(&manifest, "build_id = ?", buildID).Error; err == nil {
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		artifacts, err := generate()
		if err != nil {
			return err
		}
		if len(artifacts) == 0 {
			return errors.New("build artifacts unavailable")
		}
		manifest = BuildArtifactManifest{BuildID: buildID, Artifacts: artifacts}
		return transaction.Create(&manifest).Error
	})
	if err != nil {
		return nil, err
	}
	return manifest.Artifacts, nil
}
