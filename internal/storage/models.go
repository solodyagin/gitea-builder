package storage

import "time"

type User struct {
	CanCreateProjects    bool      `json:"can_create_projects"`
	CanStopSharedBuilds  bool      `json:"can_stop_shared_builds"`
	CanCancelSharedTasks bool      `json:"can_cancel_shared_tasks"`
	ID                   uint      `json:"id" gorm:"primaryKey"`
	Username             string    `json:"username" gorm:"uniqueIndex;not null"`
	PasswordHash         string    `json:"-"`
	Role                 string    `json:"role"`
	CreatedAt            time.Time `json:"created_at"`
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
	Host                  string    `json:"host"`
	Port                  int       `json:"port"`
	User                  string    `json:"user"`
	SSHKey                string    `json:"-"`
	HostKey               string    `json:"host_key"`
	AllowPersonalProjects bool      `json:"allow_personal_projects"`
	CreatedAt             time.Time `json:"created_at"`
}

type Project struct {
	S3Target       *DeployServer `json:"-" gorm:"-"`
	DeployServerID *uint         `json:"deploy_server_id"`
	ServerHostKey  string        `json:"-" gorm:"-"`
	OwnerID        *uint         `json:"owner_id" gorm:"index"`
	ID             uint          `json:"id" gorm:"primaryKey"`
	Name           string        `json:"name" gorm:"uniqueIndex;not null"`
	RepoURL        string        `json:"repo_url"`
	WebhookSecret  string        `json:"-"`
	TargetBranch   string        `json:"target_branch"`
	DeployHost     string        `json:"deploy_host"`
	DeployPort     int           `json:"deploy_port"`
	DeployUser     string        `json:"deploy_user"`
	DeployPath     string        `json:"deploy_path"`
	ServiceName    string        `json:"service_name"`
	BuildCommand   string        `json:"build_command"`
	ArtifactGlob   string        `json:"artifact_glob"`
	SSHKey         string        `json:"-"`
	Rootless       bool          `json:"rootless"`
	CreatedAt      time.Time     `json:"created_at"`
}

type Build struct {
	ID            uint       `json:"id" gorm:"primaryKey"`
	ProjectID     uint       `json:"project_id" gorm:"index;not null"`
	Project       Project    `json:"project" gorm:"constraint:OnDelete:RESTRICT"`
	CommitSHA     string     `json:"commit_sha" gorm:"index"`
	CommitMessage string     `json:"commit_message"`
	CommitAuthor  string     `json:"commit_author"`
	Ref           string     `json:"ref"`
	Status        string     `json:"status" gorm:"index"`
	Priority      string     `json:"priority"`
	TriggeredBy   string     `json:"triggered_by"`
	QueuedAt      time.Time  `json:"queued_at"`
	StartedAt     *time.Time `json:"started_at"`
	FinishedAt    *time.Time `json:"finished_at"`
	CancelReason  string     `json:"cancel_reason"`
	Steps         []Step     `json:"steps,omitempty"`
}

type Step struct {
	ID          uint       `json:"id" gorm:"primaryKey"`
	BuildID     uint       `json:"build_id" gorm:"index"`
	Name        string     `json:"name"`
	Position    int        `json:"position"`
	Status      string     `json:"status"`
	ExitCode    *int       `json:"exit_code"`
	StartedAt   *time.Time `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	LogFilePath string     `json:"-"`
	LogSize     int64      `json:"log_size"`
	Truncated   bool       `json:"truncated"`
	Tail        string     `json:"-"`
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

func Terminal(s string) bool {
	return s == "success" || s == "failed" || s == "cancelled" || s == "skipped"
}
