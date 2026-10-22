CREATE TABLE deploy_servers (
 id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, host TEXT NOT NULL, port INTEGER NOT NULL DEFAULT 22 CHECK(port BETWEEN 1 AND 65535),
 "user" TEXT NOT NULL, ssh_key TEXT NOT NULL, host_key TEXT NOT NULL DEFAULT '', allow_personal_projects BOOLEAN NOT NULL DEFAULT FALSE,
 created_at TIMESTAMP);
ALTER TABLE projects ADD COLUMN deploy_server_id INTEGER REFERENCES deploy_servers(id) ON DELETE RESTRICT;
CREATE INDEX projects_deploy_server_idx ON projects(deploy_server_id);
