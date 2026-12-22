ALTER TABLE delegations ADD COLUMN allows_triggers boolean NOT NULL DEFAULT false;
ALTER TABLE delegations ADD COLUMN parent_id text REFERENCES delegations;
ALTER TABLE delegations ADD CONSTRAINT no_recursive_grant CHECK(parent_id IS NULL OR NOT allows_triggers);
CREATE INDEX grant_by_parent ON delegations(parent_id) WHERE parent_id IS NOT NULL;
