-- R21: state clocks, per-handling-group reminder/escalation policy,
-- recipient-level reminder dedupe and ownership fallback. Existing rows get
-- safe defaults; a reminder only becomes due after the configured interval.
ALTER TABLE tickets ADD COLUMN status_at timestamptz NOT NULL DEFAULT clock_timestamp();
ALTER TABLE tickets ADD COLUMN progress_at timestamptz NOT NULL DEFAULT clock_timestamp();
ALTER TABLE tickets ADD COLUMN round int NOT NULL DEFAULT 1;
ALTER TABLE tickets ADD COLUMN next_check timestamptz NOT NULL DEFAULT clock_timestamp();
ALTER TABLE tickets ADD COLUMN assignment_issue boolean NOT NULL DEFAULT false;
ALTER TABLE tickets ADD COLUMN assignment_reason text NOT NULL DEFAULT '';
ALTER TABLE tickets ADD COLUMN fallback_used boolean NOT NULL DEFAULT false;
ALTER TABLE tickets ADD COLUMN fallback_from text NOT NULL DEFAULT '';
ALTER TABLE tickets ADD COLUMN applicant_invalid boolean NOT NULL DEFAULT false;
ALTER TABLE tickets ADD COLUMN reviewer_invalid boolean NOT NULL DEFAULT false;
ALTER TABLE tickets ADD COLUMN handover boolean NOT NULL DEFAULT false;
UPDATE tickets SET status_at=updated_at,progress_at=updated_at,next_check=clock_timestamp();
CREATE INDEX ticket_monitor ON tickets(next_check) WHERE status IN ('pending','processing','confirmation');

CREATE TABLE ticket_policy (
 handling_group text PRIMARY KEY,
 ack_seconds int NOT NULL DEFAULT 900 CHECK(ack_seconds BETWEEN 0 AND 2592000),
 progress_seconds int NOT NULL DEFAULT 14400 CHECK(progress_seconds BETWEEN 0 AND 2592000),
 confirm_seconds int NOT NULL DEFAULT 86400 CHECK(confirm_seconds BETWEEN 0 AND 2592000),
 escalate_seconds int NOT NULL DEFAULT 300 CHECK(escalate_seconds BETWEEN 1 AND 2592000),
 owner text NOT NULL DEFAULT '',
 fallback_group text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE ticket_reminders (
 ticket_id text NOT NULL REFERENCES tickets ON DELETE CASCADE,
 round int NOT NULL,
 kind text NOT NULL CHECK(kind IN ('unclaimed','stalled','overdue','confirmation')),
 stage text NOT NULL CHECK(stage IN ('remind','owner','fallback')),
 recipient text NOT NULL DEFAULT '',
 event_id text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 cancelled_at timestamptz,
 cancel_reason text NOT NULL DEFAULT '',
 PRIMARY KEY(ticket_id,round,kind,stage,recipient)
);
CREATE INDEX ticket_reminder_kind ON ticket_reminders(ticket_id,round,kind);
CREATE INDEX ticket_reminder_event ON ticket_reminders(event_id) WHERE event_id<>'';
