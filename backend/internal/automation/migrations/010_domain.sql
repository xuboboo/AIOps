CREATE TABLE scripts(
 template_id text NOT NULL REFERENCES records,version int NOT NULL,
 program jsonb NOT NULL,digest text NOT NULL,author text NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 review text NOT NULL DEFAULT 'pending' CHECK(review IN ('pending','accepted','rejected')),
 reviewer text,reviewed_at timestamptz,enabled boolean NOT NULL DEFAULT false,
 PRIMARY KEY(template_id,version)
);
CREATE TABLE previews(
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,subject text NOT NULL,input jsonb NOT NULL,
 digest text NOT NULL,expires_at timestamptz NOT NULL DEFAULT now()+interval '10 minutes',used_at timestamptz
);
CREATE TABLE jobs(
 id text PRIMARY KEY, template_id text NOT NULL,version int NOT NULL,group_id text NOT NULL,
 actor text NOT NULL,request_id text NOT NULL,receipt text NOT NULL,authority jsonb NOT NULL, snapshot jsonb NOT NULL,digest text NOT NULL,
 state text NOT NULL DEFAULT 'pending',reviewer text,reviewed_at timestamptz,approval jsonb,review_request text,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),expires_at timestamptz NOT NULL DEFAULT now()+interval '1 hour',
 node_id text,started_at timestamptz,ended_at timestamptz,cancelled_by text,cancelled_at timestamptz,
 reason text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),notified boolean NOT NULL DEFAULT false,
 FOREIGN KEY(template_id,version) REFERENCES scripts
);
CREATE INDEX by_job_group ON jobs(group_id,state,created_at DESC);
CREATE INDEX scheduling ON jobs(updated_at) WHERE state IN ('queued','waiting','running','cancelling');
CREATE TABLE outcomes(
 job_id text NOT NULL REFERENCES jobs,server_id text NOT NULL,step int NOT NULL,
 batch int NOT NULL,check_name text NOT NULL,state text NOT NULL DEFAULT 'pending',code text NOT NULL DEFAULT '',
 started_at timestamptz,ended_at timestamptz,value bigint,unit text,duration_ms bigint,PRIMARY KEY(job_id,server_id,step)
);
CREATE TABLE job_events(
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,job_id text NOT NULL REFERENCES jobs,actor text NOT NULL,
 request_id text NOT NULL,state text NOT NULL,note text NOT NULL DEFAULT '',at timestamptz NOT NULL DEFAULT clock_timestamp()
);
