package storage

import "time"

type User struct {
	Theme          string    `json:"theme" gorm:"not null;default:''"`
	ZitadelIssuer  string    `json:"zitadel_issuer,omitempty"`
	ZitadelSubject string    `json:"zitadel_subject,omitempty"`
	ID             uint      `json:"id" gorm:"primaryKey"`
	Username       string    `json:"username" gorm:"uniqueIndex;not null"`
	PasswordHash   string    `json:"-"`
	Role           string    `json:"role"`
	CreatedAt      time.Time `json:"created_at"`
}

type DeployServer struct {
	Kind                  string    `json:"kind"`
	S3Bucket              string    `json:"s3_bucket"`
	S3Region              string    `json:"s3_region"`
	S3Endpoint            string    `json:"s3_endpoint"`
	S3PathStyle           bool      `json:"s3_path_style"`
	S3AccessKey           string    `json:"-"`
	S3SecretKey           string    `json:"-"`
	S3SessionToken        string    `json:"-"`
	ID                    uint      `json:"id" gorm:"primaryKey"`
	Name                  string    `json:"name"`
	Description           string    `json:"description"`
	Host                  string    `json:"host"`
	Port                  int       `json:"port"`
	User                  string    `json:"user"`
	SSHKey                string    `json:"-"`
	HostKey               string    `json:"host_key"`
	AllowPersonalProjects bool      `json:"allow_personal_projects"`
	CreatedAt             time.Time `json:"created_at"`
}

// DeployTarget is one ordered rolling deployment. Paths name files, not directories.
type DeployTarget struct {
	HAProxyTargets        []HAProxyTarget `json:"haproxy_targets,omitempty"`
	PreStartCommand       string          `json:"pre_start_command"`
	RollbackCommand       string          `json:"rollback_command"`
	CommandTimeoutSeconds int             `json:"command_timeout_seconds"`

	HealthCheck *HealthCheck   `json:"health_check,omitempty"`
	ServerID    uint           `json:"server_id"`
	Artifact    string         `json:"artifact"`
	DeployPath  string         `json:"deploy_path"`
	ServiceName string         `json:"service_name"`
	Rootless    bool           `json:"rootless"`
	HAProxy     *HAProxyTarget `json:"haproxy,omitempty"`
}

type HAProxyTarget struct {
	IgnoreErrors *bool  `json:"ignore_errors,omitempty"`
	ServerID     uint   `json:"server_id"`
	Socket       string `json:"socket"`
	Backend      string `json:"backend"`
	Server       string `json:"server"`
	WaitSeconds  int    `json:"wait_seconds"`
}

type Project struct {
	AllowGitCredentialsInBuild bool   `json:"allow_git_credentials_in_build" gorm:"not null;default:false"`
	IgnoreHAProxyErrors        bool   `json:"ignore_haproxy_errors" gorm:"column:ignore_haproxy_errors;not null;default:false"`
	PreStartCommand            string `json:"pre_start_command" gorm:"not null;default:''"`
	RollbackCommand            string `json:"rollback_command" gorm:"not null;default:''"`
	CommandTimeoutSeconds      int    `json:"command_timeout_seconds" gorm:"not null;default:300"`

	Icon           string         `json:"icon" gorm:"not null;default:''"`
	GoProxy        string         `json:"go_proxy" gorm:"not null;default:''"`
	GoNoProxy      string         `json:"go_no_proxy" gorm:"not null;default:''"`
	GoNoSumDB      string         `json:"go_no_sum_db" gorm:"not null;default:''"`
	Environments   *Environments  `json:"environments" gorm:"serializer:json"`
	GitCredentials string         `json:"-"`
	HealthCheck    *HealthCheck   `json:"health_check" gorm:"serializer:json"`
	AutoRollback   bool           `json:"auto_rollback"`
	DeployTargets  []DeployTarget `json:"deploy_targets" gorm:"serializer:json;default:'[]'"`
	S3Target       *DeployServer  `json:"-" gorm:"-"`
	DeployServerID *uint          `json:"deploy_server_id"`
	ServerHostKey  string         `json:"-" gorm:"-"`
	OwnerID        *uint          `json:"owner_id" gorm:"index"`
	ID             uint           `json:"id" gorm:"primaryKey"`
	Name           string         `json:"name" gorm:"uniqueIndex;not null"`
	RepoURL        string         `json:"repo_url"`
	WebhookSecret  string         `json:"-"`
	TargetBranch   string         `json:"target_branch"`
	DeployHost     string         `json:"deploy_host"`
	DeployPort     int            `json:"deploy_port"`
	DeployUser     string         `json:"deploy_user"`
	DeployPath     string         `json:"deploy_path"`
	ServiceName    string         `json:"service_name"`
	BuildCommand   string         `json:"build_command"`
	ArtifactGlob   string         `json:"artifact_glob"`
	SSHKey         string         `json:"-"`
	Rootless       bool           `json:"rootless"`
	CreatedAt      time.Time      `json:"created_at"`
}

type Build struct {
	Environment        string     `json:"environment"`
	Promotion          bool       `json:"promotion"`
	ArtifactsExpiredAt *time.Time `json:"artifacts_expired_at"`
	LogsExpiredAt      *time.Time `json:"logs_expired_at"`
	SourceReleaseID    *uint      `json:"source_release_id"`
	ID                 uint       `json:"id" gorm:"primaryKey"`
	ProjectID          uint       `json:"project_id" gorm:"index;not null"`
	Project            Project    `json:"project" gorm:"constraint:OnDelete:RESTRICT"`
	CommitSHA          string     `json:"commit_sha" gorm:"index"`
	CommitMessage      string     `json:"commit_message"`
	CommitAuthor       string     `json:"commit_author"`
	Ref                string     `json:"ref"`
	Status             string     `json:"status" gorm:"index"`
	Priority           string     `json:"priority"`
	TriggeredBy        string     `json:"triggered_by"`
	QueuedAt           time.Time  `json:"queued_at"`
	StartedAt          *time.Time `json:"started_at"`
	FinishedAt         *time.Time `json:"finished_at"`
	CancelReason       string     `json:"cancel_reason"`
	Steps              []Step     `json:"steps,omitempty"`
}

type Step struct {
	LogExpiredAt *time.Time `json:"log_expired_at"`
	ID           uint       `json:"id" gorm:"primaryKey"`
	BuildID      uint       `json:"build_id" gorm:"index"`
	Name         string     `json:"name"`
	Position     int        `json:"position"`
	Status       string     `json:"status"`
	ExitCode     *int       `json:"exit_code"`
	StartedAt    *time.Time `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at"`
	LogFilePath  string     `json:"-"`
	LogSize      int64      `json:"log_size"`
	Truncated    bool       `json:"truncated"`
	Tail         string     `json:"-"`
}

type BuildEvent struct {
	ID        uint      `json:"id"`
	BuildID   uint      `json:"build_id" gorm:"index"`
	EventType string    `json:"event_type"`
	Payload   string    `json:"payload"`
	CreatedAt time.Time `json:"created_at"`
}

type Session struct {
	ID        string `gorm:"primaryKey"`
	UserID    uint
	ExpiresAt time.Time
	Revoked   bool
}

var StepNames = []string{"clone", "prepare", "build", "collect", "stop_service", "deploy", "start_service", "healthcheck"}

// Terminal проверяет, что статус сборки или шага является конечным.
func Terminal(status string) bool {
	return status == "success" || status == "failed" || status == "cancelled" || status == "skipped"
}

// AuthEvent хранит снимок события авторизации независимо от последующих изменений пользователя.
type AuthEvent struct {
	ID         uint      `json:"id" gorm:"primaryKey"`
	UserID     *uint     `json:"user_id"`
	Username   string    `json:"username"`
	Event      string    `json:"event"`
	Outcome    string    `json:"outcome"`
	AuthMethod string    `json:"auth_method"`
	IP         string    `json:"ip"`
	RequestID  string    `json:"request_id"`
	CreatedAt  time.Time `json:"created_at"`
}

// ArtifactPublication привязывает постоянную ссылку проекта к одному файлу и окружению.
type ArtifactPublication struct {
	ProjectID   uint   `gorm:"primaryKey;autoIncrement:false" json:"-"`
	Enabled     bool   `json:"enabled"`
	Path        string `json:"path"`
	Environment string `json:"environment"`
	TokenHash   string `json:"-"`
}
