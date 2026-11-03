package storage

// Roles возвращает встроенные роли в порядке возрастания прав.
func Roles() []string { return []string{"viewer", "developer", "admin"} }

// ValidRole проверяет принадлежность роли встроенному набору.
func ValidRole(role string) bool { return role == "viewer" || CanDevelop(role) }

// CanDevelop разрешает создание проектов и управление общими сборками.
func CanDevelop(role string) bool { return role == "developer" || role == "admin" }

// HighestRole выбирает старшую распознанную роль; неизвестные ключи не дают доступа.
func HighestRole(keys []string) (string, bool) {
	selected := ""
	for _, role := range Roles() {
		for _, key := range keys {
			if key == role {
				selected = role
				break
			}
		}
	}
	return selected, selected != ""
}
