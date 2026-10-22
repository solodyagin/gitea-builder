DROP INDEX projects_deploy_server_idx;
ALTER TABLE projects DROP COLUMN deploy_server_id;
DROP TABLE deploy_servers;
