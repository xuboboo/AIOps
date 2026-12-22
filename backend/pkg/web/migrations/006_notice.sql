CREATE TABLE notice_queue (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,resource_id text NOT NULL,
 event_id text NOT NULL,created_at timestamptz DEFAULT clock_timestamp(),
 recipient text NOT NULL,channel text NOT NULL,data jsonb NOT NULL,attempts int NOT NULL DEFAULT 0,
 next_attempt timestamptz NOT NULL DEFAULT now(),status text NOT NULL DEFAULT 'pending',
 sent_at timestamptz, UNIQUE(event_id,recipient,channel)
);
CREATE INDEX due_notices ON notice_queue(next_attempt) WHERE status='pending';
