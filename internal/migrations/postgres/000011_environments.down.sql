CREATE UNIQUE INDEX builds_pending_dedupe ON builds(project_id, commit_sha, ref) WHERE status='pending';
DROP INDEX builds_pending_environment_dedupe;
DROP INDEX releases_project_environment;
ALTER TABLE releases DROP COLUMN environment;
ALTER TABLE builds DROP COLUMN promotion;
ALTER TABLE builds DROP COLUMN environment;
ALTER TABLE projects DROP COLUMN environments;
