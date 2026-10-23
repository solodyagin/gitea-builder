ALTER TABLE releases ADD COLUMN pinned BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE releases ADD COLUMN artifacts_expired_at TIMESTAMP;
ALTER TABLE builds ADD COLUMN artifacts_expired_at TIMESTAMP;
ALTER TABLE builds ADD COLUMN logs_expired_at TIMESTAMP;
ALTER TABLE steps ADD COLUMN log_expired_at TIMESTAMP;
CREATE INDEX releases_artifact_build ON releases(artifact_build_id);
