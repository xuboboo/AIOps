-- Included in each control service's own migration transaction.
CREATE TABLE runtime_config(
 version bigint PRIMARY KEY, body jsonb NOT NULL, updated_by text NOT NULL, changed_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO runtime_config VALUES(1,'{"reconcile_seconds":10,"outbox_seconds":2,"outbox_limit":50,"max_retries":8,"cleanup_seconds":5,"lock_minutes":15,"login_failures":5,"min_password":12,"heartbeat_seconds":30,"max_jobs":100,"max_investigation":20,"external_models":false}','installer',now());
CREATE TABLE idempotency (
 subject text NOT NULL,operation text NOT NULL,key text NOT NULL,body_hash text NOT NULL,
 resource_id text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(subject,operation,key)
);
CREATE TABLE outbox (
 event_id text PRIMARY KEY, type text NOT NULL, occurred_at timestamptz NOT NULL DEFAULT now(), actor text NOT NULL,
 request_id text NOT NULL, resource_id text NOT NULL, data jsonb NOT NULL, destination text NOT NULL,
 attempts int NOT NULL DEFAULT 0,next_attempt timestamptz NOT NULL DEFAULT now(),sent_at timestamptz,dead_at timestamptz
);
CREATE INDEX due_events ON outbox(next_attempt) WHERE sent_at IS NULL AND dead_at IS NULL;
CREATE TABLE inbox(event_id text PRIMARY KEY, source text NOT NULL,body_hash text NOT NULL,received_at timestamptz DEFAULT now());
