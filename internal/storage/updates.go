package storage

// UpdatePublication хранит настройки и зашифрованный ключ проекта; секреты исключены из JSON.
type UpdatePublication struct {
	ProjectID       uint   `gorm:"primaryKey;autoIncrement:false" json:"-"`
	Enabled         bool   `json:"enabled"`
	Environment     string `json:"environment"`
	BaseURL         string `json:"base_url"`
	LinuxBinary     string `json:"linux_binary"`
	LinuxMetadata   string `json:"linux_metadata"`
	WindowsBinary   string `json:"windows_binary"`
	WindowsMetadata string `json:"windows_metadata"`
	Revision        uint   `json:"-"`
	KeyID           string `json:"key_id"`
	PublicKey       string `json:"public_key"`
	PrivateKey      string `json:"-"`
	ActiveBuildID   *uint  `json:"active_build_id"`
	LastError       string `json:"last_error"`
}

// UpdateBundle содержит подписанный манифест отдельно от пользовательских артефактов.
type UpdateBundle struct {
	BuildID         uint   `gorm:"primaryKey;autoIncrement:false"`
	Platform        string `gorm:"primaryKey"`
	ProjectID       uint
	ArtifactBuildID uint
	Revision        uint
	KeyID           string
	BinaryPath      string
	SHA256          string
	Manifest        []byte
	Signature       []byte
}
