-- Managed Alertmanager control plane (T05). One global route/group/inhibit
-- policy is generated into Alertmanager's config file and hot-reloaded; the
-- Alertmanager silences themselves remain in Alertmanager's own storage and
-- are managed through the platform API.
CREATE TABLE alertmanager_settings (
 id boolean PRIMARY KEY DEFAULT true CHECK (id),
 group_by text[] NOT NULL DEFAULT ARRAY['alertname','aiops_environment','aiops_target_id'],
 group_wait_seconds int NOT NULL DEFAULT 30 CHECK (group_wait_seconds BETWEEN 0 AND 3600),
 group_interval_seconds int NOT NULL DEFAULT 300 CHECK (group_interval_seconds BETWEEN 1 AND 86400),
 repeat_interval_seconds int NOT NULL DEFAULT 14400 CHECK (repeat_interval_seconds BETWEEN 60 AND 604800),
 resolve_timeout_seconds int NOT NULL DEFAULT 300 CHECK (resolve_timeout_seconds BETWEEN 1 AND 3600),
 inhibit_rules jsonb NOT NULL DEFAULT '[]'::jsonb,
 config_hash text NOT NULL DEFAULT '',
 applied_at timestamptz,
 apply_error text NOT NULL DEFAULT '',
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 revision int NOT NULL DEFAULT 1
);
INSERT INTO alertmanager_settings(id) VALUES (true) ON CONFLICT DO NOTHING;
