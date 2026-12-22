-- Each business service has its own instances. No foreign keys cross schemas.
CREATE TABLE records(
 id text PRIMARY KEY, kind text NOT NULL, group_id text NOT NULL, name text NOT NULL,
 natural_key text, state text NOT NULL, revision integer NOT NULL DEFAULT 1, data jsonb NOT NULL,
 creator text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
 deleted_at timestamptz, CHECK (group_id<>'' AND state<>'' AND name<>'' AND jsonb_typeof(data)='object')
);
CREATE UNIQUE INDEX live_record_key ON records(kind,natural_key) WHERE deleted_at IS NULL;
CREATE INDEX record_kind ON records(kind,updated_at DESC) WHERE deleted_at IS NULL;
CREATE TABLE record_history (
 id text NOT NULL REFERENCES records, revision integer NOT NULL, snapshot jsonb NOT NULL, actor text NOT NULL,
 request_id text NOT NULL, known_at timestamptz NOT NULL DEFAULT clock_timestamp(), PRIMARY KEY(id,revision)
);
CREATE INDEX known_history ON record_history(id,known_at DESC);
