CREATE TABLE notification_profiles (
 user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 email TEXT NOT NULL DEFAULT '', pending_email TEXT NOT NULL DEFAULT '',
 verification_hash TEXT NOT NULL DEFAULT '', verification_expires_at TIMESTAMPTZ, verification_sent_at TIMESTAMPTZ,
 verification_window TIMESTAMPTZ, verification_count INTEGER NOT NULL DEFAULT 0,
 email_version BIGINT NOT NULL DEFAULT 1, revision BIGINT NOT NULL DEFAULT 1,
 enabled BOOLEAN NOT NULL DEFAULT FALSE, subscribed BOOLEAN NOT NULL DEFAULT FALSE,
 events TEXT NOT NULL DEFAULT '["build.failed","build.recovered"]',
 environments TEXT NOT NULL DEFAULT '["","staging","production"]', after_event_id BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX notification_email_unique ON notification_profiles(email) WHERE email <> '';
CREATE UNIQUE INDEX notification_verification_unique ON notification_profiles(verification_hash) WHERE verification_hash <> '';
CREATE TABLE notification_subscriptions (
 user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 project_id BIGINT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
 mode TEXT NOT NULL CHECK(mode IN ('inherit','custom','off')),
 events TEXT NOT NULL, environments TEXT NOT NULL,
 revision BIGINT NOT NULL DEFAULT 1, after_event_id BIGINT NOT NULL DEFAULT 0,
 PRIMARY KEY(user_id, project_id)
);
ALTER TABLE notification_deliveries ADD COLUMN kind TEXT NOT NULL DEFAULT '';
ALTER TABLE notification_deliveries ADD COLUMN recipient_id BIGINT NOT NULL DEFAULT 0;
ALTER TABLE notification_deliveries ADD COLUMN email_version BIGINT NOT NULL DEFAULT 0;
ALTER TABLE notification_deliveries ADD COLUMN preference_hash TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX notification_personal_event ON notification_deliveries(build_event_id,recipient_id) WHERE kind = 'personal_email';
