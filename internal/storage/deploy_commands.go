package storage

import (
	"errors"
	"strings"
	"time"
)

// ValidateDeployCommands проверяет пару скриптов и обязательное восстановление без включения команд в ошибки.
func ValidateDeployCommands(prepare, rollback string, timeout int, autoRollback bool) error {
	if timeout != 0 && (timeout < 1 || timeout > 3600) {
		return errors.New("command timeout must be 1–3600 seconds")
	}
	if strings.ContainsRune(prepare, 0) || strings.ContainsRune(rollback, 0) {
		return errors.New("deployment commands must not contain NUL")
	}
	prepared, compensated := strings.TrimSpace(prepare) != "", strings.TrimSpace(rollback) != ""
	if prepared != compensated {
		return errors.New("pre_start_command and rollback_command must be configured together")
	}
	if prepared && !autoRollback {
		return errors.New("deployment commands require auto_rollback")
	}
	return nil
}

// CommandTimeout возвращает ограничение скрипта, сохраняя совместимость с прежними JSON-настройками целей.
func CommandTimeout(seconds int) time.Duration {
	if seconds == 0 {
		seconds = 300
	}
	return time.Duration(seconds) * time.Second
}
