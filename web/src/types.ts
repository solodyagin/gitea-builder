export interface User {
	id: number;
	username: string;
	role: 'admin' | 'operator' | 'viewer';
	can_create_projects: boolean;
	can_stop_shared_builds: boolean;
	can_cancel_shared_tasks: boolean;
}

export interface DeployServer {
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

export interface Project {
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
	artifact_glob: string;
	rootless: boolean;
}

export interface Step {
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

export const terminal = (s: string) => ['success', 'failed', 'cancelled', 'skipped'].includes(s);

export function duration(start: string | null, end: string | null) {
	if (!start) return '—';
	const seconds = Math.max(0, Math.floor(((end ? Date.parse(end) : Date.now()) - Date.parse(start)) / 1000));
	return `${Math.floor(seconds / 60)}м ${seconds % 60}с`;
}
