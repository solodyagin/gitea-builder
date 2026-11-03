ALTER TABLE users ADD COLUMN role_next TEXT NOT NULL DEFAULT 'viewer' CHECK(role_next IN ('admin','developer','viewer'));
UPDATE users SET role_next = CASE WHEN role = 'admin' THEN 'admin' WHEN role = 'operator' OR can_create_projects OR can_stop_shared_builds OR can_cancel_shared_tasks THEN 'developer' ELSE 'viewer' END;
ALTER TABLE users DROP COLUMN role;
ALTER TABLE users RENAME COLUMN role_next TO role;
ALTER TABLE users DROP COLUMN can_create_projects;
ALTER TABLE users DROP COLUMN can_stop_shared_builds;
ALTER TABLE users DROP COLUMN can_cancel_shared_tasks;
UPDATE sessions SET revoked = TRUE;
