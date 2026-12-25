-- The sanitized failure code of an event the relay could not hand over. It
-- holds no event data and no remote response body.
ALTER TABLE outbox ADD COLUMN last_error text NOT NULL DEFAULT '';
