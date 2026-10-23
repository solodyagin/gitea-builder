ALTER TABLE users ADD COLUMN zitadel_issuer TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN zitadel_subject TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX users_zitadel_identity ON users(zitadel_issuer, zitadel_subject) WHERE zitadel_subject <> '';
