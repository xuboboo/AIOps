CREATE TABLE distribution (
 id text PRIMARY KEY REFERENCES records, enabled_since timestamptz NOT NULL DEFAULT now(),
 threshold_seconds int NOT NULL DEFAULT 0, rule_id text, rule_key text, policy_at timestamptz
);
CREATE TABLE devices (
 id text PRIMARY KEY REFERENCES records,project_id text NOT NULL REFERENCES distribution,customer text NOT NULL,
 family text NOT NULL,platform text NOT NULL,arch text NOT NULL,enabled_since timestamptz NOT NULL DEFAULT now(),
 last_contact timestamptz, round_start timestamptz, round_key text, confirmed text NOT NULL, latest bigint NOT NULL DEFAULT 0,
 last_checked timestamptz, target text,UNIQUE(project_id,id)
);
CREATE INDEX timeout_lookup ON devices(project_id,last_contact);
CREATE TABLE packages (
 id text PRIMARY KEY,project_id text NOT NULL REFERENCES distribution,version text NOT NULL,manifest jsonb NOT NULL,digest text NOT NULL,
 state text NOT NULL DEFAULT 'draft',created_at timestamptz NOT NULL DEFAULT now(),created_by text NOT NULL,
 frozen_at timestamptz,published_at timestamptz,stopped_at timestamptz,seq bigint UNIQUE,
 UNIQUE(project_id,version),UNIQUE(project_id,id)
);
CREATE SEQUENCE publication_serial;
CREATE TABLE package_items (
 package_id text NOT NULL REFERENCES packages,artifact_id text NOT NULL REFERENCES artifacts,PRIMARY KEY(package_id,artifact_id)
);
CREATE TABLE upgrades (
 id text PRIMARY KEY,project_id text NOT NULL,terminal_id text NOT NULL,package_id text NOT NULL,attempt int NOT NULL,
 started_at timestamptz NOT NULL DEFAULT now(),current_version text NOT NULL,status text NOT NULL DEFAULT 'unreported',
 result_at timestamptz,result_digest text,reported_version text,reason text,last_step int NOT NULL DEFAULT 0,
 UNIQUE(terminal_id,package_id,attempt),FOREIGN KEY(project_id,terminal_id) REFERENCES devices(project_id,id),
 FOREIGN KEY(project_id,package_id) REFERENCES packages(project_id,id)
);
CREATE TABLE download_grants (
 hash text PRIMARY KEY, task_id text NOT NULL REFERENCES upgrades,artifact_id text NOT NULL REFERENCES artifacts,
 issued_at timestamptz NOT NULL DEFAULT now(),expires_at timestamptz NOT NULL,downloaded_at timestamptz
);
CREATE INDEX task_files ON download_grants(task_id,artifact_id);
CREATE TABLE device_activity (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,project_id text NOT NULL REFERENCES distribution,terminal_id text REFERENCES devices,
 request_id text NOT NULL,task_id text REFERENCES upgrades,operation text NOT NULL,outcome text NOT NULL,at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX device_history ON device_activity(project_id,at);
