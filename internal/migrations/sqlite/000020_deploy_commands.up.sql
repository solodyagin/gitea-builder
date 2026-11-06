ALTER TABLE projects ADD COLUMN pre_start_command TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN rollback_command TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN command_timeout_seconds INTEGER NOT NULL DEFAULT 300;
