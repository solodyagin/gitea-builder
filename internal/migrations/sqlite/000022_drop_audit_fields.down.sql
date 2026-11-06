-- Удалённые имена полей не восстанавливаются.
ALTER TABLE audit_events ADD COLUMN fields TEXT NOT NULL DEFAULT '[]';
