CREATE INDEX asset_env_idx ON records(kind,(data->>'environment')) WHERE deleted_at IS NULL;
CREATE INDEX asset_parent_idx ON records((data->>'server_id')) WHERE deleted_at IS NULL;
CREATE INDEX asset_dependencies_idx ON records USING gin((data->'dependencies')) WHERE kind='business';
CREATE TABLE usages (resource_id text NOT NULL REFERENCES records, consumer text NOT NULL, ref text NOT NULL, PRIMARY KEY(resource_id,consumer,ref));
