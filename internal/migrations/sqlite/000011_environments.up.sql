ALTER TABLE projects ADD COLUMN environments TEXT;
ALTER TABLE builds ADD COLUMN environment TEXT NOT NULL DEFAULT '';
ALTER TABLE builds ADD COLUMN promotion BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE releases ADD COLUMN environment TEXT NOT NULL DEFAULT '';
CREATE INDEX releases_project_environment ON releases(project_id, environment, id);
DROP INDEX builds_pending_dedupe;
CREATE UNIQUE INDEX builds_pending_environment_dedupe ON builds(project_id, commit_sha, ref, environment) WHERE status='pending';
