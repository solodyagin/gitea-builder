DROP TABLE releases;
ALTER TABLE builds DROP COLUMN source_release_id;
ALTER TABLE projects DROP COLUMN auto_rollback;
ALTER TABLE projects DROP COLUMN health_check;
