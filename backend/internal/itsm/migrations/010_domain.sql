CREATE TABLE routing (
 application_group text NOT NULL,category text NOT NULL,handling_group text NOT NULL,
 channels text[] NOT NULL DEFAULT '{}',reviewer text NOT NULL DEFAULT '',revision int NOT NULL DEFAULT 1,
 PRIMARY KEY(application_group,category)
);
CREATE SEQUENCE ticket_numbers;
CREATE TABLE tickets (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,
 number text UNIQUE NOT NULL DEFAULT 'WO-'||to_char(clock_timestamp(),'YYYYMMDD')||'-'||nextval('ticket_numbers')::text,
 title text NOT NULL,description text NOT NULL,category text NOT NULL,urgency text NOT NULL,
 status text NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','processing','confirmation','closed','withdrawn')),
 application_group text NOT NULL,handling_group text NOT NULL,
 applicant text NOT NULL DEFAULT '',handler text NOT NULL DEFAULT '',reviewer text NOT NULL DEFAULT '',
 business_id text NOT NULL DEFAULT '',resource_id text NOT NULL DEFAULT '',
 incident_id text UNIQUE, result text NOT NULL DEFAULT '',expected_at timestamptz,closed_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 revision int NOT NULL DEFAULT 1
);
CREATE INDEX ticket_queue ON tickets(handling_group,status,updated_at DESC);
CREATE INDEX my_requests ON tickets(applicant,application_group);
CREATE TABLE timeline(
 id text PRIMARY KEY,ticket_id text NOT NULL REFERENCES tickets,action text NOT NULL,actor text NOT NULL,
 before_state text NOT NULL,after_state text NOT NULL,note text NOT NULL,handler text NOT NULL,handling_group text NOT NULL,
 revision int NOT NULL,episode_id text NOT NULL DEFAULT '',at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX ticket_history ON timeline(ticket_id,at);
CREATE TABLE attachments(
 id text PRIMARY KEY,ticket_id text NOT NULL REFERENCES tickets,actor text NOT NULL,
 name text NOT NULL,object jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE episodes(
 incident_id text NOT NULL REFERENCES tickets(incident_id),episode_id text NOT NULL,
 occurred_at timestamptz NOT NULL,source_event text NOT NULL UNIQUE,
 recovered_at timestamptz,reminder text, PRIMARY KEY(incident_id,episode_id)
);
CREATE TABLE pending_recovery(
 incident_id text NOT NULL,episode_id text NOT NULL,recovered_at timestamptz NOT NULL,PRIMARY KEY(incident_id,episode_id)
);
