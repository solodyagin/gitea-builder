CREATE TABLE deploy_servers (
 id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL UNIQUE, host TEXT NOT NULL, port INTEGER NOT NULL DEFAULT 22 CHECK(port BETWEEN 1 AND 65535),
 "user" TEXT NOT NULL, ssh_key TEXT NOT NULL, host_key TEXT NOT NULL DEFAULT '', allow_personal_projects BOOLEAN NOT NULL DEFAULT FALSE,
 created_at TIMESTAMPTZ);
ALTER TABLE projects ADD COLUMN deploy_server_id BIGINT REFERENCES deploy_servers(id) ON DELETE RESTRICT;
CREATE INDEX projects_deploy_server_idx ON projects(deploy_server_id);
