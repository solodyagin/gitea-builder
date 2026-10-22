ALTER TABLE users ADD COLUMN can_create_projects BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE users ADD COLUMN can_stop_shared_builds BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE users ADD COLUMN can_cancel_shared_tasks BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE projects ADD COLUMN owner_id INTEGER REFERENCES users(id);
CREATE INDEX projects_owner_id_idx ON projects(owner_id);
