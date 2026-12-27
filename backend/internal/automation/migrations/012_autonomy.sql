-- Closed-loop autonomy v1: armed remediation policies, derived autonomous
-- jobs, and one run record per matched alert episode.
ALTER TABLE jobs ADD COLUMN policy_id text NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN remediation_run_id text NOT NULL DEFAULT '';

CREATE TABLE remediation_policies(
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,
 name text NOT NULL,
 description text NOT NULL DEFAULT '',
 group_id text NOT NULL,
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','armed','paused','expired')),
 creator text NOT NULL,
 armed_by text,
 armed_at timestamptz,
 expires_at timestamptz,
 arm_seconds int NOT NULL DEFAULT 3600 CHECK(arm_seconds BETWEEN 300 AND 86400),
 match_environment text NOT NULL DEFAULT '',
 match_rule text NOT NULL DEFAULT '',
 match_metric text NOT NULL DEFAULT '',
 match_severity text NOT NULL DEFAULT '',
 priority int NOT NULL DEFAULT 0 CHECK(priority BETWEEN 0 AND 100),
 template_id text NOT NULL,
 template_version int NOT NULL,
 targets jsonb NOT NULL,
 batch_size int NOT NULL DEFAULT 1 CHECK(batch_size BETWEEN 1 AND 5),
 timeout_seconds int NOT NULL DEFAULT 20 CHECK(timeout_seconds BETWEEN 2 AND 45),
 channels text[] NOT NULL DEFAULT ARRAY['inbox']::text[],
 cooldown_seconds int NOT NULL DEFAULT 1800 CHECK(cooldown_seconds BETWEEN 0 AND 86400),
 max_per_hour int NOT NULL DEFAULT 1 CHECK(max_per_hour BETWEEN 1 AND 10),
 plan jsonb NOT NULL,
 authority jsonb,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 revision int NOT NULL DEFAULT 1
);
CREATE INDEX remediation_policy_group ON remediation_policies(group_id,state,priority DESC,created_at);

CREATE TABLE remediation_runs(
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,
 policy_id text NOT NULL REFERENCES remediation_policies,
 group_id text NOT NULL,
 incident_id text NOT NULL,
 episode_id text NOT NULL,
 rule_id text NOT NULL DEFAULT '',
 external_id text NOT NULL DEFAULT '',
 target_id text NOT NULL,
 environment text NOT NULL DEFAULT '',
 severity text NOT NULL DEFAULT '',
 metric text NOT NULL DEFAULT '',
 value double precision,
 template_id text NOT NULL,
 template_version int NOT NULL,
 job_id text NOT NULL DEFAULT '',
 state text NOT NULL DEFAULT 'dispatching' CHECK(state IN ('dispatching','running','succeeded','failed','unknown')),
 stage text NOT NULL DEFAULT 'dispatching',
 detail text NOT NULL DEFAULT '',
 alert_snapshot jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 ended_at timestamptz,
 UNIQUE(policy_id,episode_id)
);
CREATE INDEX remediation_run_group ON remediation_runs(group_id,created_at DESC);
CREATE INDEX remediation_run_active ON remediation_runs(state,updated_at) WHERE state IN ('dispatching','running');

CREATE TABLE remediation_events(
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,
 run_id text NOT NULL REFERENCES remediation_runs ON DELETE CASCADE,
 at timestamptz NOT NULL DEFAULT clock_timestamp(),
 actor text NOT NULL DEFAULT '',
 state text NOT NULL DEFAULT '',
 note text NOT NULL DEFAULT ''
);
CREATE INDEX remediation_event_run ON remediation_events(run_id,at,id);
