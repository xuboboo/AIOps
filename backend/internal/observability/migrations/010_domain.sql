-- Only availability and integrity metadata live here. Metric values stay in
-- the independently administered time-series backend.
CREATE TABLE windows (
 monitor_id text NOT NULL REFERENCES records, metric text NOT NULL, sample_ms bigint NOT NULL,
 value_digest text NOT NULL,available_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(monitor_id,metric,sample_ms)
);
CREATE INDEX visible_samples ON windows(monitor_id,metric,available_at DESC);
CREATE TABLE backend_claims(
 instance_id text PRIMARY KEY REFERENCES records,connection_id text NOT NULL UNIQUE,
 fingerprint text NOT NULL,storage_id text NOT NULL UNIQUE,verified_at timestamptz DEFAULT now()
);
CREATE UNIQUE INDEX one_peer_per_store ON backend_claims(fingerprint);
