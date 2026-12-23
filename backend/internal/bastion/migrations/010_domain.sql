CREATE TABLE applications(
 id text PRIMARY KEY,policy_id text NOT NULL REFERENCES records,policy_revision int NOT NULL,actor text NOT NULL,group_id text NOT NULL,
 server_id text NOT NULL,account_id text NOT NULL,reason text NOT NULL,ticket_id text,incident_id text,
 requested_from timestamptz NOT NULL,requested_to timestamptz NOT NULL,operations text[] NOT NULL,
 request_id text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),revision int NOT NULL DEFAULT 1,state text NOT NULL,
 reviewer text,reviewed_at timestamptz,remarks text,valid_from timestamptz,valid_to timestamptz,allowed text[],
 review_grant jsonb,digest text,consumed_at timestamptz,terminated_by text,terminated_at timestamptz
);
CREATE INDEX open_requests ON applications(server_id,account_id,created_at);
CREATE TABLE reviews(
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,application_id text NOT NULL REFERENCES applications,revision int NOT NULL,
 state text NOT NULL,actor text NOT NULL,at timestamptz NOT NULL DEFAULT now(),remarks text NOT NULL,request_id text NOT NULL
);
CREATE TABLE sessions(
 id text PRIMARY KEY,application_id text UNIQUE NOT NULL REFERENCES applications,actor text NOT NULL,group_id text NOT NULL,
 server_id text NOT NULL,account_id text NOT NULL,policy_id text NOT NULL,request_id text NOT NULL,receipt text NOT NULL,
 state text NOT NULL,reason text NOT NULL DEFAULT '',target jsonb NOT NULL,authority jsonb NOT NULL,operations text[] NOT NULL,
 issued_at timestamptz NOT NULL DEFAULT now(),expires_at timestamptz NOT NULL,idle_seconds int NOT NULL,
 ticket_hash text UNIQUE,ticket_expires timestamptz NOT NULL,gateway_fp text,lease_hash text,
 started_at timestamptz,last_activity timestamptz,last_beat timestamptz,ended_at timestamptz,terminated_by text,terminated_at timestamptz,
 recording boolean NOT NULL,retain_until timestamptz NOT NULL,archive jsonb,archived_at timestamptz,purged_at timestamptz,
 sealed boolean NOT NULL DEFAULT false,next_check timestamptz NOT NULL DEFAULT now(),reported boolean NOT NULL DEFAULT false
);
CREATE INDEX session_acl ON sessions(server_id,account_id,state);
CREATE INDEX session_archive ON sessions(next_check) WHERE NOT sealed;
CREATE TABLE operations(
 id text PRIMARY KEY,session_id text NOT NULL REFERENCES sessions,seq bigserial UNIQUE,kind text NOT NULL,label text NOT NULL,
 risk text NOT NULL DEFAULT 'low',status text NOT NULL,started_at timestamptz NOT NULL DEFAULT clock_timestamp(),ended_at timestamptz,
 output text NOT NULL DEFAULT '',bytes int,sha256 text,request_id text NOT NULL
);
CREATE UNIQUE INDEX one_operation ON operations(session_id) WHERE status='pending';
CREATE INDEX ops_query ON operations(session_id,seq);
CREATE TABLE playback_log (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,session_id text NOT NULL REFERENCES sessions,actor text NOT NULL,
 request_id text NOT NULL,at timestamptz NOT NULL DEFAULT clock_timestamp(),digest text NOT NULL
);
