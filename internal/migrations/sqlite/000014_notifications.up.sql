CREATE TABLE notification_rules (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    environment TEXT NOT NULL DEFAULT '',
    channel TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    events TEXT NOT NULL DEFAULT '[]',
    after_event_id INTEGER NOT NULL DEFAULT 0,
    UNIQUE(project_id, environment, channel)
);
CREATE TABLE notification_cursors (
    id INTEGER PRIMARY KEY,
    last_event_id INTEGER NOT NULL DEFAULT 0
);
INSERT INTO notification_cursors(id,last_event_id) SELECT 1, COALESCE(MAX(id),0) FROM build_events;
CREATE TABLE notification_deliveries (
    id TEXT PRIMARY KEY,
    project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    rule_id INTEGER,
    build_event_id INTEGER,
    build_id INTEGER,
    environment TEXT NOT NULL DEFAULT '',
    channel TEXT NOT NULL,
    event TEXT NOT NULL,
    status TEXT NOT NULL CHECK(status IN ('pending','delivered','failed','cancelled')),
    attempt_count INTEGER NOT NULL DEFAULT 0,
    next_attempt_at DATETIME NOT NULL,
    created_at DATETIME NOT NULL,
    finished_at DATETIME,
    error_kind TEXT NOT NULL DEFAULT '',
    endpoint_hash TEXT NOT NULL,
    payload TEXT NOT NULL,
    UNIQUE(build_event_id,rule_id)
);
CREATE INDEX notification_deliveries_due ON notification_deliveries(status,next_attempt_at,id);
CREATE INDEX notification_deliveries_project ON notification_deliveries(project_id,created_at,id);
CREATE TABLE notification_attempts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    delivery_id TEXT NOT NULL REFERENCES notification_deliveries(id) ON DELETE CASCADE,
    number INTEGER NOT NULL,
    status_code INTEGER NOT NULL,
    error_kind TEXT NOT NULL DEFAULT '',
    duration_ms INTEGER NOT NULL,
    created_at DATETIME NOT NULL,
    UNIQUE(delivery_id,number)
);
