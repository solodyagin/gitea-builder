DROP INDEX projects_owner_id_idx;
ALTER TABLE projects DROP COLUMN owner_id;
ALTER TABLE users DROP COLUMN can_cancel_shared_tasks;
ALTER TABLE users DROP COLUMN can_stop_shared_builds;
ALTER TABLE users DROP COLUMN can_create_projects;
