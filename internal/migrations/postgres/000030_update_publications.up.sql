CREATE TABLE update_publications (
 project_id BIGINT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
 enabled BOOLEAN NOT NULL DEFAULT FALSE,
 environment TEXT NOT NULL DEFAULT '' CHECK (environment IN ('', 'staging', 'production')),
 base_url TEXT NOT NULL DEFAULT '',
 linux_binary TEXT NOT NULL DEFAULT '',
 linux_metadata TEXT NOT NULL DEFAULT '',
 windows_binary TEXT NOT NULL DEFAULT '',
 windows_metadata TEXT NOT NULL DEFAULT '',
 revision BIGINT NOT NULL DEFAULT 1,
 key_id TEXT NOT NULL DEFAULT '',
 public_key TEXT NOT NULL DEFAULT '',
 private_key TEXT NOT NULL DEFAULT '',
 active_build_id BIGINT REFERENCES builds(id) ON DELETE SET NULL,
 last_error TEXT NOT NULL DEFAULT ''
);
CREATE TABLE update_bundles (
 build_id BIGINT NOT NULL REFERENCES builds(id) ON DELETE CASCADE,
 platform TEXT NOT NULL CHECK (platform IN ('linux-amd64','windows-amd64')),
 project_id BIGINT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
 artifact_build_id BIGINT NOT NULL REFERENCES builds(id) ON DELETE CASCADE,
 revision BIGINT NOT NULL,
 key_id TEXT NOT NULL,
 binary_path TEXT NOT NULL,
 sha256 TEXT NOT NULL,
 manifest BYTEA NOT NULL,
 signature BYTEA NOT NULL,
 PRIMARY KEY (build_id, platform)
);
CREATE INDEX update_bundles_digest ON update_bundles(project_id, platform, sha256);
