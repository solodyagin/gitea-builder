// Package updates проверяет и подписывает комплекты обновлений вне сборочных контейнеров.
package updates

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

// Manifest описывает подписанный контракт обновления приложения.
type Manifest struct {
	ID              string   `json:"id"`
	Version         string   `json:"version"`
	OS              string   `json:"os"`
	Arch            string   `json:"arch"`
	URL             string   `json:"url"`
	SHA256          string   `json:"sha256"`
	Schema          uint     `json:"schema"`
	SourceSchemaMin uint     `json:"source_schema_min"`
	SourceSchemaMax uint     `json:"source_schema_max"`
	CompatibleFrom  []string `json:"compatible_from"`
}

// Service хранит только серверную конфигурацию; сборкам ключи не передаются.
type Service struct {
	DB     *gorm.DB
	Config *config.Config
}

// SafePath запрещает неоднозначные пути и выход из каталога артефактов.
func SafePath(name string) bool {
	return fs.ValidPath(name) && name != "." && !strings.ContainsAny(name, "\\\x00\r\n")
}

// ValidBase разрешает только абсолютный HTTPS-префикс без секретов, query и fragment.
func ValidBase(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == "" && !parsed.ForceQuery && parsed.Opaque == "" && !strings.ContainsAny(raw, "\r\n")
}

// ChannelURL возвращает постоянный адрес манифеста выбранной платформы.
func ChannelURL(settings storage.UpdatePublication, platform string) string {
	return fmt.Sprintf("%s/api/projects/%d/updates/%s/latest.manifest.json", strings.TrimRight(settings.BaseURL, "/"), settings.ProjectID, platform)
}

// BinaryURL формирует неизменяемый адрес бинарника до подписания манифеста.
func BinaryURL(settings storage.UpdatePublication, platform, digest string) string {
	return fmt.Sprintf("%s/api/projects/%d/updates/%s/binaries/%s", strings.TrimRight(settings.BaseURL, "/"), settings.ProjectID, platform, digest)
}

// GenerateKey создаёт ключ проекта и связывает зашифрованный секрет с его идентификатором.
func GenerateKey(secret []byte, projectID uint) (keyID, public, encrypted string, err error) {
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", "", err
	}
	defer clear(private)
	digest := sha256.Sum256(pub)
	keyID = hex.EncodeToString(digest[:])
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "", "", "", err
	}
	public = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	encrypted, err = storage.Encrypt(secret, fmt.Sprintf("%d:%s:%s", projectID, keyID, base64.StdEncoding.EncodeToString(private)))
	return keyID, public, encrypted, err
}

// Snapshot фиксирует конфигурацию до запуска сборки без чтения закрытого ключа.
func (service *Service) Snapshot(ctx context.Context, build storage.Build) (*storage.UpdatePublication, error) {
	var settings storage.UpdatePublication
	err := service.DB.WithContext(ctx).Omit("private_key").Where("project_id = ? AND enabled = ? AND environment = ?", build.ProjectID, true, build.Environment).Take(&settings).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("update publication settings unavailable")
	}
	var project storage.Project
	if err := service.DB.WithContext(ctx).First(&project, build.ProjectID).Error; err != nil {
		return nil, errors.New("update publication project unavailable")
	}
	if (project.Environments == nil && settings.Environment != "") || (project.Environments != nil && settings.Environment != "staging" && settings.Environment != "production") {
		return nil, errors.New("update publication environment changed")
	}
	return &settings, nil
}

// Source определяет исходный комплект обычной сборки, продвижения или отката.
func (service *Service) Source(ctx context.Context, build storage.Build) (uint, error) {
	if build.SourceReleaseID == nil {
		return build.ID, nil
	}
	var release storage.Release
	if err := service.DB.WithContext(ctx).Where("id = ? AND project_id = ? AND artifacts_expired_at IS NULL", *build.SourceReleaseID, build.ProjectID).First(&release).Error; err != nil {
		return 0, errors.New("update source unavailable")
	}
	return release.ArtifactBuildID, nil
}

// OpenRoot открывает числовой каталог без символьных ссылок в его корне.
func OpenRoot(directory string, buildID uint) (*os.Root, error) {
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("update artifacts unavailable")
	}
	parent, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	opened, err := parent.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("update artifact root changed")
	}
	name := strconv.FormatUint(uint64(buildID), 10)
	info, err = parent.Lstat(name)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("update artifacts unavailable")
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err = root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, errors.New("update artifact root changed")
	}
	return root, nil
}

// OpenFile разрешает только обычный файл без ссылок во всех компонентах пути.
func OpenFile(root *os.Root, name string) (*os.File, error) {
	if !SafePath(name) {
		return nil, errors.New("invalid update artifact path")
	}
	parts := strings.Split(name, "/")
	for index := range parts {
		info, err := root.Lstat(strings.Join(parts[:index+1], "/"))
		if err != nil || info.Mode()&os.ModeSymlink != 0 || (index < len(parts)-1 && !info.IsDir()) || (index == len(parts)-1 && !info.Mode().IsRegular()) {
			return nil, errors.New("unsafe update artifact")
		}
	}
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

// readFile читает ограниченный файл и проверяет отмену между блоками.
func readFile(ctx context.Context, root *os.Root, name string, limit int64) ([]byte, error) {
	file, err := OpenFile(root, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return nil, errors.New("invalid update artifact size")
	}
	data := make([]byte, 0, info.Size())
	buffer := make([]byte, 32*1024)
	reader := io.LimitReader(file, limit+1)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		count, err := reader.Read(buffer)
		data = append(data, buffer[:count]...)
		if int64(len(data)) > limit {
			return nil, errors.New("update artifact size exceeded")
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if int64(len(data)) != info.Size() {
		return nil, errors.New("update artifact changed")
	}
	return data, nil
}

// CopyBinary копирует ограниченный бинарник и вычисляет SHA-256 с проверкой отмены.
func CopyBinary(ctx context.Context, root *os.Root, name string, destination io.Writer) (string, error) {
	file, err := OpenFile(root, name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 128<<20 {
		return "", errors.New("invalid update binary size")
	}
	hash := sha256.New()
	writer := io.MultiWriter(destination, hash)
	reader := io.LimitReader(file, info.Size()+1)
	buffer := make([]byte, 32*1024)
	var copied int64
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		count, readErr := reader.Read(buffer)
		if count > 0 {
			written, writeErr := writer.Write(buffer[:count])
			if writeErr != nil {
				return "", writeErr
			}
			if written != count {
				return "", io.ErrShortWrite
			}
			copied += int64(count)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}
	if copied != info.Size() {
		return "", errors.New("update binary changed")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// ValidDigest проверяет SHA-256 в канонической записи.
func ValidDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && value == hex.EncodeToString(decoded)
}

// Prepare проверяет оба комплекта и подписывает их, не изменяя активную публикацию.
// Вызывающий удерживает AssetGuard до завершения активации.
func (service *Service) Prepare(ctx context.Context, build storage.Build, settings storage.UpdatePublication) ([]storage.UpdateBundle, error) {
	sourceID, err := service.Source(ctx, build)
	if err != nil {
		return nil, err
	}
	var source storage.Build
	if err := service.DB.WithContext(ctx).Where("id = ? AND project_id = ? AND artifacts_expired_at IS NULL", sourceID, build.ProjectID).First(&source).Error; err != nil {
		return nil, errors.New("update source unavailable")
	}
	var collected int64
	if err := service.DB.WithContext(ctx).Model(&storage.Step{}).Where("build_id = ? AND name = ? AND status = ?", sourceID, "collect", "success").Count(&collected).Error; err != nil || collected == 0 {
		return nil, errors.New("update artifacts not collected")
	}
	root, err := OpenRoot(service.Config.Builder.ArtifactsDir, sourceID)
	if err != nil {
		return nil, errors.New("update artifacts unavailable")
	}
	defer root.Close()
	var current storage.UpdatePublication
	if err := service.DB.WithContext(ctx).Where("project_id = ? AND revision = ? AND key_id = ? AND enabled = ?", build.ProjectID, settings.Revision, settings.KeyID, true).Take(&current).Error; err != nil {
		return nil, errors.New("update publication changed during build")
	}
	plaintext, err := storage.Decrypt(service.Config.SecretKey, current.PrivateKey)
	if err != nil {
		return nil, errors.New("update signing key unavailable")
	}
	prefix := fmt.Sprintf("%d:%s:", build.ProjectID, settings.KeyID)
	encoded, ok := strings.CutPrefix(plaintext, prefix)
	if !ok {
		return nil, errors.New("update signing key binding mismatch")
	}
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid update signing key")
	}
	defer clear(key)
	digest := sha256.Sum256(ed25519.PrivateKey(key).Public().(ed25519.PublicKey))
	if hex.EncodeToString(digest[:]) != settings.KeyID {
		return nil, errors.New("update signing key mismatch")
	}
	bundles := make([]storage.UpdateBundle, 0, 2)
	for _, target := range []struct{ os, binary, metadata string }{{"linux", settings.LinuxBinary, settings.LinuxMetadata}, {"windows", settings.WindowsBinary, settings.WindowsMetadata}} {
		metadata, err := readFile(ctx, root, target.metadata, 1<<20)
		if err != nil {
			return nil, fmt.Errorf("%s update metadata unavailable or unsafe", target.os)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(metadata, &fields); err != nil {
			return nil, fmt.Errorf("%s update metadata invalid", target.os)
		}
		for _, name := range []string{"version", "os", "arch", "schema", "source_schema_min", "source_schema_max", "compatible_from"} {
			if raw, ok := fields[name]; !ok || string(raw) == "null" {
				return nil, fmt.Errorf("%s update metadata field missing", target.os)
			}
		}
		var manifest Manifest
		if err := json.Unmarshal(metadata, &manifest); err != nil {
			return nil, fmt.Errorf("%s update metadata invalid", target.os)
		}
		if strings.TrimSpace(manifest.Version) == "" || manifest.OS != target.os || manifest.Arch != "amd64" || manifest.SourceSchemaMin > manifest.SourceSchemaMax || manifest.Schema < manifest.SourceSchemaMax {
			return nil, fmt.Errorf("%s update metadata incompatible", target.os)
		}
		for _, id := range manifest.CompatibleFrom {
			if !ValidDigest(id) {
				return nil, fmt.Errorf("%s update compatibility digest invalid", target.os)
			}
		}
		if manifest.CompatibleFrom == nil {
			manifest.CompatibleFrom = []string{}
		}
		digest, err := CopyBinary(ctx, root, target.binary, io.Discard)
		if err != nil {
			return nil, fmt.Errorf("%s update binary unavailable or unsafe", target.os)
		}
		platform := target.os + "-amd64"
		manifest.SHA256 = digest
		manifest.ID = manifest.SHA256
		manifest.URL = BinaryURL(settings, platform, manifest.ID)
		data, err := json.Marshal(manifest)
		if err != nil || len(data) > 1<<20 {
			return nil, errors.New("update manifest size exceeded")
		}
		bundles = append(bundles, storage.UpdateBundle{BuildID: build.ID, Platform: platform, ProjectID: build.ProjectID, ArtifactBuildID: sourceID, Revision: settings.Revision, KeyID: settings.KeyID, BinaryPath: target.binary, SHA256: manifest.SHA256, Manifest: data, Signature: ed25519.Sign(key, data)})
	}
	return bundles, nil
}

// Activate атомарно регистрирует оба комплекта после повторной проверки конфигурации.
func Activate(transaction *gorm.DB, build storage.Build, settings storage.UpdatePublication, bundles []storage.UpdateBundle) error {
	var current storage.UpdatePublication
	if err := transaction.Clauses(clause.Locking{Strength: "UPDATE"}).Where("project_id = ?", build.ProjectID).Take(&current).Error; err != nil {
		return err
	}
	var project storage.Project
	if err := transaction.First(&project, build.ProjectID).Error; err != nil {
		return err
	}
	if !current.Enabled || current.Revision != settings.Revision || current.KeyID != settings.KeyID || current.Environment != build.Environment || (project.Environments == nil && current.Environment != "") || (project.Environments != nil && current.Environment == "") {
		return errors.New("update publication changed during build")
	}
	if len(bundles) != 2 {
		return errors.New("incomplete update publication")
	}
	if err := transaction.Create(&bundles).Error; err != nil {
		return err
	}
	return transaction.Model(&current).Updates(map[string]any{"active_build_id": build.ID, "last_error": ""}).Error
}
