ALTER TABLE projects ADD COLUMN health_check TEXT;
ALTER TABLE projects ADD COLUMN auto_rollback BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE builds ADD COLUMN source_release_id BIGINT;
CREATE TABLE releases (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 project_id BIGINT NOT NULL REFERENCES projects(id),
 build_id BIGINT NOT NULL UNIQUE REFERENCES builds(id),
 artifact_build_id BIGINT NOT NULL REFERENCES builds(id),
 source_release_id BIGINT REFERENCES releases(id),
 commit_sha TEXT NOT NULL,
 status TEXT NOT NULL,
 artifacts TEXT NOT NULL DEFAULT '[]',
 targets TEXT NOT NULL DEFAULT '[]',
 created_at TIMESTAMP,
 finished_at TIMESTAMP
);
CREATE INDEX releases_project ON releases(project_id,id);
