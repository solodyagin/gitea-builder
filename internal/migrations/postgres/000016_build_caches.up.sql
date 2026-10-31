CREATE TABLE build_caches (
    project_id BIGINT PRIMARY KEY,
    volume_name TEXT NOT NULL UNIQUE,
    last_used_at TIMESTAMPTZ NOT NULL
);
