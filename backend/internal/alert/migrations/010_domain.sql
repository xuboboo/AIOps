CREATE TABLE incidents(
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text, rule_id text NOT NULL REFERENCES records,
 source_id text NOT NULL REFERENCES records, group_id text NOT NULL,
 target text NOT NULL, environment text NOT NULL,dimension text NOT NULL, identity text UNIQUE NOT NULL,
 linked boolean NOT NULL DEFAULT false, created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE episodes(
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,incident_id text NOT NULL REFERENCES incidents,
 since timestamptz NOT NULL,last_seen timestamptz NOT NULL, received_at timestamptz DEFAULT clock_timestamp(),
 recovered_at timestamptz,ack_at timestamptz,closed_at timestamptz,handler text NOT NULL DEFAULT '',
 count int NOT NULL DEFAULT 1, value double precision, severity text NOT NULL,revision int NOT NULL DEFAULT 1,
 muted_until timestamptz,escalated_at timestamptz,route_error boolean NOT NULL DEFAULT false,
 UNIQUE(incident_id,since)
);
CREATE UNIQUE INDEX one_open ON episodes(incident_id) WHERE recovered_at IS NULL;
CREATE TABLE timeline(
 event_id text PRIMARY KEY,incident_id text NOT NULL REFERENCES incidents,episode_id text NOT NULL REFERENCES episodes,
 actor text NOT NULL,action text NOT NULL,at timestamptz NOT NULL DEFAULT clock_timestamp(),note text NOT NULL,
 snapshot jsonb NOT NULL
);
CREATE INDEX historical_state ON timeline(incident_id,at DESC);
CREATE TABLE receipts(
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,source_id text NOT NULL REFERENCES records,
 message_id text NOT NULL,digest text NOT NULL,stage text NOT NULL,reason text NOT NULL DEFAULT '',
 rule_id text,episode_id text,incident_id text,kind text NOT NULL,
 fields jsonb NOT NULL, received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 replayed_at timestamptz,UNIQUE(source_id,stage,message_id)
);
CREATE TABLE verified_sources(
 source_id text NOT NULL REFERENCES records,rule_id text NOT NULL REFERENCES records,
 source_version int NOT NULL,rule_version int NOT NULL,started_at timestamptz NOT NULL,ended_at timestamptz,
 PRIMARY KEY(source_id,rule_id,source_version,rule_version,started_at)
);
CREATE TABLE silences(
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text, rule_id text NOT NULL REFERENCES records,
 starts_at timestamptz NOT NULL,ends_at timestamptz NOT NULL,reason text NOT NULL,owner text NOT NULL,
 cancelled_at timestamptz,CHECK (starts_at<ends_at)
);
