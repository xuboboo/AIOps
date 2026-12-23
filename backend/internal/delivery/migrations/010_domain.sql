CREATE TABLE pipelines (
 id text PRIMARY KEY REFERENCES records, live int NOT NULL, trigger_authority jsonb,
 hook_enabled boolean NOT NULL DEFAULT false, next_trigger timestamptz, last_commit text, blocked_reason text
);
CREATE TABLE versions (
 id text NOT NULL REFERENCES pipelines,version int NOT NULL,content jsonb NOT NULL,
 actor text NOT NULL, summary text NOT NULL, digest text NOT NULL,restored_from int,at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(id,version)
);
CREATE TABLE builds (
 id text PRIMARY KEY,seq bigserial UNIQUE,project_id text NOT NULL REFERENCES records,
 pipeline_id text NOT NULL REFERENCES pipelines,version int NOT NULL,repository_id text NOT NULL REFERENCES records,
 actor text NOT NULL,request_id text NOT NULL,receipt text NOT NULL,trigger_type text NOT NULL,event_id text NOT NULL,
 event_digest text NOT NULL,commit_id text NOT NULL,ref text NOT NULL,
 parameter text NOT NULL,source jsonb NOT NULL,authority jsonb NOT NULL,
 state text NOT NULL,phase text NOT NULL DEFAULT '',reason text NOT NULL DEFAULT '',node_id text,
 queued_at timestamptz NOT NULL DEFAULT clock_timestamp(),started_at timestamptz,ended_at timestamptz,
 cancel_reason text,cancelled_at timestamptz,cancelled_by text,previous_build text REFERENCES builds,
 next_check timestamptz NOT NULL DEFAULT clock_timestamp(),notified boolean NOT NULL DEFAULT false,
 UNIQUE(pipeline_id,trigger_type,event_id),FOREIGN KEY(pipeline_id,version) REFERENCES versions
);
CREATE UNIQUE INDEX build_lock ON builds(pipeline_id) WHERE state IN ('queued','waiting','running','cancelling','unknown','confirm');
CREATE INDEX active_builds ON builds(next_check) WHERE NOT notified;
CREATE TABLE build_steps(
 build_id text NOT NULL REFERENCES builds,step int NOT NULL,kind text NOT NULL,mode text NOT NULL,state text NOT NULL,
 started_at timestamptz,ended_at timestamptz,output text NOT NULL DEFAULT '',evidence jsonb NOT NULL DEFAULT '{}',
 PRIMARY KEY(build_id,step)
);
CREATE TABLE artifacts (
 id text PRIMARY KEY,project_id text NOT NULL REFERENCES records,build_id text REFERENCES builds,
 name text NOT NULL,kind text NOT NULL,digest text NOT NULL,bytes bigint NOT NULL,object jsonb NOT NULL,manifest text NOT NULL DEFAULT '',
 actor text NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),retired_at timestamptz,
 UNIQUE(build_id,kind)
);
CREATE TABLE releases (
 id text PRIMARY KEY REFERENCES records,actor text NOT NULL,action text NOT NULL,origin text NOT NULL,
 artifact_id text NOT NULL REFERENCES artifacts,application_id text NOT NULL REFERENCES records,environment_id text NOT NULL REFERENCES records,
 previous_id text REFERENCES releases,snapshot jsonb NOT NULL,digest text NOT NULL,authority jsonb,receipt text,reviewer text,approval jsonb,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),requested_at timestamptz,request_id text,reviewed_at timestamptz,decision text,cancelled_at timestamptz,cancelled_by text,cancel_reason text,
 state text NOT NULL DEFAULT 'draft',node_id text,started_at timestamptz,ended_at timestamptz,
 reason text NOT NULL DEFAULT '',proof jsonb NOT NULL DEFAULT '{}',next_check timestamptz NOT NULL DEFAULT clock_timestamp(),
 notified boolean NOT NULL DEFAULT false
);
CREATE UNIQUE INDEX release_lock ON releases(application_id,environment_id)
 WHERE state IN ('pending','queued','waiting','running','cancelling','unknown');
CREATE INDEX active_releases ON releases(next_check) WHERE NOT notified;
CREATE TABLE live_releases (
 application_id text NOT NULL REFERENCES records,environment_id text NOT NULL REFERENCES records,
 release_id text NOT NULL REFERENCES releases, PRIMARY KEY(application_id,environment_id)
);
CREATE TABLE run_events (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,run_id text NOT NULL,kind text NOT NULL,actor text NOT NULL,
 at timestamptz NOT NULL DEFAULT clock_timestamp(),stage text NOT NULL,state text NOT NULL,request_id text NOT NULL
);
CREATE INDEX timeline ON run_events(run_id,at);
