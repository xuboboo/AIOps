-- R11: inspection jobs hold shared read occupancy on each target while active.
ALTER TABLE jobs ADD COLUMN occupancy_id text NOT NULL DEFAULT '';
