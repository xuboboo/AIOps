CREATE TABLE messages(
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,service_id text NOT NULL REFERENCES services,event_id text NOT NULL,
 recipient text NOT NULL REFERENCES users,group_id text NOT NULL REFERENCES groups,channel text NOT NULL,
 permission text NOT NULL,resource_type text NOT NULL,resource_id text NOT NULL,
 reference text NOT NULL, state text NOT NULL, path text NOT NULL, occurred_at timestamptz NOT NULL,
 digest text NOT NULL,read_at timestamptz,delivered_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 UNIQUE(service_id,event_id,recipient,channel)
);
CREATE INDEX messages_recipient ON messages(recipient,occurred_at DESC);
