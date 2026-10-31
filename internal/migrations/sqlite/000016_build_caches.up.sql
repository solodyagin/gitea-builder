CREATE TABLE build_caches (
    project_id INTEGER PRIMARY KEY,
    volume_name TEXT NOT NULL UNIQUE,
    last_used_at DATETIME NOT NULL
);
