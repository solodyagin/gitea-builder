CREATE TABLE auth_events (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 user_id BIGINT,
 username TEXT NOT NULL,
 event TEXT NOT NULL CHECK(event IN ('auth.login', 'auth.logout')),
 outcome TEXT NOT NULL CHECK(outcome IN ('success', 'failure')),
 auth_method TEXT NOT NULL,
 ip TEXT NOT NULL,
 request_id TEXT NOT NULL,
 created_at DATETIME NOT NULL
);
CREATE INDEX auth_events_created ON auth_events(created_at, id);
CREATE INDEX auth_events_result ON auth_events(event, outcome, id);
