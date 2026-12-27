-- Project-scoped automation tokens for OTA versions created by CI.
CREATE TABLE ota_project_tokens (
 id text PRIMARY KEY,
 project_id text NOT NULL REFERENCES distribution,
 name text NOT NULL,
 hash text NOT NULL UNIQUE,
 created_by text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 expires_at timestamptz NOT NULL,
 revoked_at timestamptz,
 last_used_at timestamptz
);
CREATE INDEX ota_project_tokens_project ON ota_project_tokens(project_id);
CREATE UNIQUE INDEX ota_project_tokens_live_name ON ota_project_tokens(project_id,name) WHERE revoked_at IS NULL;
