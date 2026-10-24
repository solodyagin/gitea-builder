CREATE TABLE gitea_deliveries (
    build_id INTEGER PRIMARY KEY REFERENCES builds(id) ON DELETE CASCADE,
    status TEXT NOT NULL,
    repo_hash TEXT NOT NULL,
    settings_hash TEXT NOT NULL,
    succeeded BOOLEAN NOT NULL DEFAULT FALSE,
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt_at DATETIME NOT NULL
);

CREATE INDEX builds_gitea_context ON builds(project_id, LOWER(commit_sha), environment, id);
