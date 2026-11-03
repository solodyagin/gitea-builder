ALTER TABLE users ADD COLUMN can_create_projects BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE users ADD COLUMN can_stop_shared_builds BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE users ADD COLUMN can_cancel_shared_tasks BOOLEAN NOT NULL DEFAULT FALSE;
UPDATE users SET can_create_projects = TRUE WHERE role = 'developer';
ALTER TABLE users ADD COLUMN role_previous TEXT NOT NULL DEFAULT 'viewer' CHECK(role_previous IN ('admin','operator','viewer'));
UPDATE users SET role_previous = CASE WHEN role = 'developer' THEN 'operator' ELSE role END;
ALTER TABLE users DROP COLUMN role;
ALTER TABLE users RENAME COLUMN role_previous TO role;
UPDATE sessions SET revoked = TRUE;
