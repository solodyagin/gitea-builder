CREATE TABLE artifact_publications (
 project_id BIGINT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
 enabled BOOLEAN NOT NULL DEFAULT FALSE,
 path TEXT NOT NULL DEFAULT '',
 environment TEXT NOT NULL DEFAULT '' CHECK (environment IN ('', 'staging', 'production')),
 token_hash TEXT NOT NULL DEFAULT ''
);
