DROP INDEX releases_artifact_build;
ALTER TABLE steps DROP COLUMN log_expired_at;
ALTER TABLE builds DROP COLUMN logs_expired_at;
ALTER TABLE builds DROP COLUMN artifacts_expired_at;
ALTER TABLE releases DROP COLUMN artifacts_expired_at;
ALTER TABLE releases DROP COLUMN pinned;
