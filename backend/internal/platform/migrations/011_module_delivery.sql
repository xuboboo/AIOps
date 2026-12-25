-- The latest outbox report of one module. Events stay in the module's own
-- schema; only counts and the identifiers of dead letters are held here.
CREATE TABLE module_delivery (
 service_id text PRIMARY KEY REFERENCES services,
 pending integer NOT NULL DEFAULT 0, oldest_seconds bigint, dead integer NOT NULL DEFAULT 0,
 failed_notices integer NOT NULL DEFAULT 0, samples jsonb NOT NULL DEFAULT '[]',
 reported_at timestamptz, requeue boolean NOT NULL DEFAULT false
);
