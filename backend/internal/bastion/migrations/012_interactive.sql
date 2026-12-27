-- T10 full SSH access: interactive session mode, verbose-looking terminal
-- events, and durable command records. Recordings are sealed from
-- terminal_events when a session finishes; command rows are never purged.
ALTER TABLE sessions ADD COLUMN mode text NOT NULL DEFAULT 'readonly';
ALTER TABLE sessions ADD COLUMN cols int NOT NULL DEFAULT 92;
ALTER TABLE sessions ADD COLUMN rows int NOT NULL DEFAULT 20;
UPDATE sessions s SET mode = COALESCE(
  (SELECT p.data->>'mode' FROM records p WHERE p.id = s.policy_id), 'readonly');

CREATE TABLE commands(
 id text PRIMARY KEY,
 session_id text NOT NULL REFERENCES sessions,
 seq bigserial UNIQUE,
 command text NOT NULL,
 risk text NOT NULL DEFAULT 'low',
 decision text NOT NULL,
 reason text NOT NULL DEFAULT '',
 started_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 request_id text NOT NULL
);
CREATE INDEX commands_session ON commands(session_id, seq);

CREATE TABLE terminal_events(
 session_id text NOT NULL REFERENCES sessions,
 seq bigint NOT NULL,
 offset_ms bigint NOT NULL,
 direction text NOT NULL CHECK (direction IN ('i','o')),
 data bytea NOT NULL,
 PRIMARY KEY (session_id, seq)
);
