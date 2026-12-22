-- Deployment-owned capability routes. Module manifests alone confer no
-- authority to dispatch work to a pool or to select unrelated resources.
CREATE TABLE dispatch_routes(
 service_id text NOT NULL REFERENCES services,
 pool text NOT NULL CHECK (pool IN ('ops','build','release')),
 capability text NOT NULL,
 target_permission text NOT NULL,
 PRIMARY KEY(service_id,pool,capability)
);
ALTER TABLE dispatch ADD COLUMN lease_hash text;
ALTER TABLE dispatch ADD COLUMN worker_fp text;
ALTER TABLE dispatch ADD COLUMN attempts int NOT NULL DEFAULT 0;
ALTER TABLE dispatch ADD COLUMN next_offer timestamptz DEFAULT clock_timestamp();
ALTER TABLE dispatch ADD COLUMN claimed_at timestamptz;
ALTER TABLE dispatch ADD COLUMN completed_at timestamptz;
ALTER TABLE dispatch ADD COLUMN failure text;
CREATE INDEX dispatch_wait ON dispatch(next_offer) WHERE state='waiting';
CREATE INDEX dispatch_capacity ON dispatch(node_id,state);
