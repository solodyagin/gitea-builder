CREATE TABLE disabled_zitadel_identities (
 issuer TEXT NOT NULL,
 subject TEXT NOT NULL,
 PRIMARY KEY (issuer, subject)
);
CREATE TABLE user_identity_lock (
 id INTEGER PRIMARY KEY CHECK (id = 1),
 normalized BOOLEAN NOT NULL DEFAULT FALSE
);
INSERT INTO user_identity_lock (id) VALUES (1);
