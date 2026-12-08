DROP INDEX notification_personal_event;
ALTER TABLE notification_deliveries DROP COLUMN preference_hash;
ALTER TABLE notification_deliveries DROP COLUMN email_version;
ALTER TABLE notification_deliveries DROP COLUMN recipient_id;
ALTER TABLE notification_deliveries DROP COLUMN kind;
DROP TABLE notification_subscriptions;
DROP TABLE notification_profiles;
