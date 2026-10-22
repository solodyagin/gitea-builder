ALTER TABLE deploy_servers ADD COLUMN kind TEXT NOT NULL DEFAULT 'ssh' CHECK(kind IN ('ssh', 's3'));
ALTER TABLE deploy_servers ADD COLUMN s3_bucket TEXT NOT NULL DEFAULT '';
ALTER TABLE deploy_servers ADD COLUMN s3_region TEXT NOT NULL DEFAULT '';
ALTER TABLE deploy_servers ADD COLUMN s3_endpoint TEXT NOT NULL DEFAULT '';
ALTER TABLE deploy_servers ADD COLUMN s3_path_style BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE deploy_servers ADD COLUMN s3_access_key TEXT NOT NULL DEFAULT '';
ALTER TABLE deploy_servers ADD COLUMN s3_secret_key TEXT NOT NULL DEFAULT '';
ALTER TABLE deploy_servers ADD COLUMN s3_session_token TEXT NOT NULL DEFAULT '';
