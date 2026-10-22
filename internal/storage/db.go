package storage

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"

	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func Open(driver, dsn string) (*gorm.DB, error) {
	var dial gorm.Dialector
	switch driver {
	case "sqlite":
		if dsn != ":memory:" {
			if e := os.MkdirAll(filepath.Dir(dsn), 0o700); e != nil {
				return nil, e
			}
		}
		dial = sqlite.Open(dsn)
	case "postgres":
		dial = postgres.Open(dsn)
	default:
		return nil, errors.New("unsupported database driver")
	}
	db, e := gorm.Open(dial, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if e != nil {
		return nil, e
	}
	sql, e := db.DB()
	if e != nil {
		return nil, e
	}
	if driver == "sqlite" {
		sql.SetMaxOpenConns(1)
		db.Exec("PRAGMA foreign_keys=ON")
		db.Exec("PRAGMA journal_mode=WAL")
		db.Exec("PRAGMA busy_timeout=5000")
	}
	return db, nil
}

func Encrypt(key []byte, s string) (string, error) {
	b, e := aes.NewCipher(key)
	if e != nil {
		return "", e
	}
	g, e := cipher.NewGCM(b)
	if e != nil {
		return "", e
	}
	n := make([]byte, g.NonceSize())
	if _, e = rand.Read(n); e != nil {
		return "", e
	}
	return base64.StdEncoding.EncodeToString(g.Seal(n, n, []byte(s), nil)), nil
}

func Decrypt(key []byte, s string) (string, error) {
	b, e := aes.NewCipher(key)
	if e != nil {
		return "", e
	}
	g, e := cipher.NewGCM(b)
	if e != nil {
		return "", e
	}
	v, e := base64.StdEncoding.DecodeString(s)
	if e != nil || len(v) < g.NonceSize() {
		return "", errors.New("invalid encrypted secret")
	}
	p, e := g.Open(nil, v[:g.NonceSize()], v[g.NonceSize():], nil)
	return string(p), e
}
