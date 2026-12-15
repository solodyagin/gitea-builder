export interface User {
	theme?: '' | 'light' | 'dark';
	zitadel_subject?: string;
	zitadel_issuer?: string;
	id: number;
	username: string;
	role: 'admin' | 'developer' | 'viewer';
}

export interface DeployServer {
	description: string;
	kind: 'ssh' | 's3';
	s3_bucket: string;
	s3_region: string;
	s3_endpoint: string;
	s3_path_style: boolean;
	id: number;
	name: string;
	host: string;
	port: number;
	user: string;
	host_key: string;
	allow_personal_projects: boolean;
}

export interface HealthCheck {
	url: string;
	expected_status: number;
	timeout_seconds: number;
	successes: number;
}

export interface DeployCommands {
	pre_start_command?: string;
	rollback_command?: string;
	command_timeout_seconds?: number;
}

export interface HAProxyTarget {
	ignore_errors?: boolean;
	server_id: number;
	socket: string;
	backend: string;
	server: string;
	wait_seconds: number;
}

export interface DeployTarget extends DeployCommands {
	health_check?: HealthCheck | null;
	server_id: number;
	artifact: string;
	deploy_path: string;
	service_name: string;
	rootless: boolean;
	haproxy?: HAProxyTarget;
	haproxy_targets?: HAProxyTarget[];
}

export interface EnvironmentConfig {
	deploy_targets: DeployTarget[];
	health_check: HealthCheck | null;
	auto_rollback: boolean;
}
export interface Environments {
	staging: EnvironmentConfig;
	production: EnvironmentConfig;
}

export interface Project extends DeployCommands {
	icon: string;
	environments?: Environments | null;
	git_credentials_configured?: boolean;
	allow_git_credentials_in_build?: boolean;
	health_check?: HealthCheck | null;
	auto_rollback?: boolean;
	ignore_haproxy_errors?: boolean;
	deploy_targets?: DeployTarget[];
	deploy_server_id: number | null;
	owner_id: number | null;
	id: number;
	name: string;
	repo_url: string;
	target_branch: string;
	deploy_host: string;
	deploy_port: number;
	deploy_user: string;
	deploy_path: string;
	service_name: string;
	build_command: string;
	go_proxy: string;
	go_no_proxy: string;
	go_no_sum_db: string;
	artifact_glob: string;
	rootless: boolean;
}

export interface Step {
	log_expired_at?: string | null;
	id: number;
	name: string;
	status: string;
	position: number;
	started_at: string | null;
	finished_at: string | null;
	exit_code: number | null;
	truncated: boolean;
}

export interface Build {
	environment?: string;
	promotion?: boolean;
	artifacts_expired_at?: string | null;
	logs_expired_at?: string | null;
	source_release_id?: number | null;
	id: number;
	project_id: number;
	project: Project;
	commit_sha: string;
	commit_message: string;
	commit_author: string;
	ref: string;
	status: string;
	priority: string;
	queued_at: string;
	started_at: string | null;
	finished_at: string | null;
	cancel_reason: string;
	steps: Step[];
}

export interface LogLine {
	ts: string;
	stream: string;
	line: string;
}

/** Проверяет, является ли статус сборки или шага конечным. */
export const terminal = (s: string) => ['success', 'failed', 'cancelled', 'skipped'].includes(s);

/** Форматирует длительность в минутах и секундах; для активного шага использует текущее время. */
export function duration(start: string | null, end: string | null) {
	if (!start) return '—';
	const seconds = Math.max(0, Math.floor(((end ? Date.parse(end) : Date.now()) - Date.parse(start)) / 1000));
	return `${Math.floor(seconds / 60)}м ${seconds % 60}с`;
}

export interface AuthEvent {
	id: number;
	user_id: number | null;
	username: string;
	event: 'auth.login' | 'auth.logout';
	outcome: 'success' | 'failure';
	auth_method: string;
	ip: string;
	request_id: string;
	created_at: string;
}

export interface Artifact {
	path: string;
	size: number;
	sha256: string;
}

export interface Release {
	environment?: string;
	pinned?: boolean;
	artifacts_expired_at?: string | null;
	id: number;
	project_id: number;
	build_id: number;
	artifact_build_id: number;
	source_release_id: number | null;
	commit_sha: string;
	status: string;
	created_at: string;
	finished_at: string | null;
	artifacts: Artifact[];
	targets: { host: string; deploy_path: string; service_name: string; status: string }[];
}

export interface StorageReport {
	policy: { enabled: boolean; artifact_days: number; log_days: number; keep_artifacts: number; max_bytes: number; min_free_bytes: number };
	interval_seconds: number;
	usage: {
		artifacts_bytes: number;
		logs_bytes: number;
		backup_bytes: number;
		total_bytes: number;
		protected_artifacts: number;
		disks: { device: number; total_bytes: number; free_bytes: number }[];
		over_limit: boolean;
		low_disk: boolean;
	};
	dry_run: boolean;
	artifact_sets: number;
	log_sets: number;
	reclaimable_bytes: number;
	freed_bytes: number;
	last_run: string | null;
	last_error: boolean;
}

export interface AuditEvent {
	id: number;
	user_id: number | null;
	username: string;
	actor_type: 'user' | 'webhook';
	action: string;
	resource_type: string;
	resource_id: number | null;
	project_id: number | null;
	build_id: number | null;
	environment: string;
	affected_count: number | null;
	duplicate: boolean | null;
	outcome: 'success' | 'failure';
	status_code: number;
	ip: string;
	request_id: string;
	created_at: string;
}

export interface NotificationRule {
	id?: number;
	environment: string;
	channel: string;
	enabled: boolean;
	events: string[];
}

export interface NotificationDelivery {
	id: string;
	project_id: number;
	build_id: number | null;
	environment: string;
	channel: string;
	event: string;
	status: 'pending' | 'delivered' | 'failed' | 'cancelled';
	attempt_count: number;
	next_attempt_at: string;
	created_at: string;
	finished_at: string | null;
	error_kind: string;
	attempts: { id: number; number: number; status_code: number; error_kind: string; duration_ms: number; created_at: string }[];
}

export interface PersonalNotificationProfile {
	email: string;
	pending_email: string;
	enabled: boolean;
	subscribed: boolean;
	events: string[];
	environments: string[];
}

export interface PersonalNotificationSubscription {
	mode: 'inherit' | 'custom' | 'off';
	events: string[];
	environments: string[];
}

export interface ArtifactPublication {
	enabled: boolean;
	path: string;
	environment: '' | 'staging' | 'production';
	has_token: boolean;
}

export interface UpdatePublication {
	enabled: boolean;
	environment: string;
	base_url: string;
	linux_binary: string;
	linux_metadata: string;
	windows_binary: string;
	windows_metadata: string;
	key_id: string;
	public_key: string;
	active_build_id: number | null;
	last_error: string;
}

export interface UpdatePublicationResponse {
	settings: UpdatePublication;
	links: Record<string, string>;
}
