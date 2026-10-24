CREATE TABLE audit_events (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 user_id BIGINT,
 username TEXT NOT NULL,
 actor_type TEXT NOT NULL CHECK(actor_type IN ('user','webhook')),
 action TEXT NOT NULL,
 resource_type TEXT NOT NULL,
 resource_id BIGINT,
 project_id BIGINT,
 build_id BIGINT,
 environment TEXT NOT NULL DEFAULT '',
 fields TEXT NOT NULL DEFAULT '[]',
 affected_count INTEGER,
 duplicate BOOLEAN,
 outcome TEXT NOT NULL CHECK(outcome IN ('success','failure')),
 status_code INTEGER NOT NULL,
 ip TEXT NOT NULL,
 request_id TEXT NOT NULL,
 created_at DATETIME NOT NULL
);
CREATE INDEX audit_events_created ON audit_events(created_at,id);
CREATE INDEX audit_events_action ON audit_events(action,outcome,id);
CREATE INDEX audit_events_project ON audit_events(project_id,id);
CREATE INDEX audit_events_user ON audit_events(user_id,id);
CREATE INDEX audit_events_resource ON audit_events(resource_type,resource_id,id);
CREATE INDEX audit_events_build ON audit_events(build_id,id);
