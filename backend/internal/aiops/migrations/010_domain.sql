CREATE TABLE conversations(
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,subject text NOT NULL,group_id text NOT NULL,
 name text NOT NULL,created_at timestamptz DEFAULT clock_timestamp(),deleted_at timestamptz
);
CREATE INDEX personal ON conversations(subject,created_at DESC) WHERE deleted_at IS NULL;
CREATE TABLE policies(
 revision integer NOT NULL,group_id text NOT NULL,body jsonb NOT NULL,actor text NOT NULL,at timestamptz DEFAULT clock_timestamp(),
 PRIMARY KEY(group_id,revision)
);
CREATE TABLE analysis_run(
 id text PRIMARY KEY,conversation text NOT NULL REFERENCES conversations,subject text NOT NULL,group_id text NOT NULL,
 parent_id text REFERENCES analysis_run ON DELETE SET NULL,request_id text NOT NULL,trace_id text NOT NULL,scope jsonb NOT NULL,
 analysis_cutoff timestamptz NOT NULL,window_start timestamptz NOT NULL,policy_version integer NOT NULL,
 rule_version text NOT NULL,source text NOT NULL,duration_ms int NOT NULL,
 status text NOT NULL,missing jsonb NOT NULL,at timestamptz NOT NULL DEFAULT clock_timestamp(),
 expires_at timestamptz NOT NULL,reason text NOT NULL,access_checks jsonb NOT NULL
);
CREATE INDEX by_subject ON analysis_run(subject,at DESC);
CREATE TABLE evidence_ref(
 analysis_id text NOT NULL REFERENCES analysis_run ON DELETE CASCADE,position int NOT NULL,body jsonb NOT NULL,
 PRIMARY KEY(analysis_id,position)
);
CREATE TABLE candidate(
 analysis_id text NOT NULL REFERENCES analysis_run ON DELETE CASCADE,rank int NOT NULL,body jsonb NOT NULL,
 PRIMARY KEY(analysis_id,rank)
);
CREATE TABLE feedback(
 analysis_id text NOT NULL REFERENCES analysis_run ON DELETE CASCADE,subject text NOT NULL,helpful boolean NOT NULL,
 category text NOT NULL,suggestion text NOT NULL,at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(analysis_id,subject)
);
CREATE TABLE model_attempts(
 call_id text PRIMARY KEY,analysis_id text NOT NULL REFERENCES analysis_run ON DELETE CASCADE,
 attempt int NOT NULL,model_id text NOT NULL,model_version int NOT NULL,price_version int NOT NULL,
 in_tokens int,out_tokens int,cost numeric,started_at timestamptz NOT NULL,duration_ms int NOT NULL,outcome text NOT NULL,
 UNIQUE(analysis_id,attempt)
);
CREATE TABLE protected_spans(
 trace_id text NOT NULL,span_id text NOT NULL,parent_id text NOT NULL,name text NOT NULL,
 started_at timestamptz NOT NULL,duration_ms integer NOT NULL,attrs jsonb NOT NULL,
 PRIMARY KEY(trace_id,span_id)
);
CREATE TABLE evaluation_reports(
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,group_id text NOT NULL,actor text NOT NULL,
 dataset_version text NOT NULL,metrics jsonb NOT NULL,at timestamptz NOT NULL DEFAULT clock_timestamp()
);
