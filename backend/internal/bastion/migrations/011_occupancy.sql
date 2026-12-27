-- R11: an approved bastion session holds a read or write occupancy on its target.
ALTER TABLE sessions ADD COLUMN occupancy_id text NOT NULL DEFAULT '';
