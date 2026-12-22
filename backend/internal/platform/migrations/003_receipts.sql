CREATE TABLE audit_subject (
  receipt text PRIMARY KEY DEFAULT gen_random_uuid()::text,
  service_id text NOT NULL REFERENCES services,
  request_id text NOT NULL,
  actor text NOT NULL REFERENCES users,
  recorded_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_receipt_time ON audit_subject(recorded_at);
