-- R06/R11: release write occupancy is acquired in the platform before dispatch.
ALTER TABLE releases ADD COLUMN occupancy_id text NOT NULL DEFAULT '';
