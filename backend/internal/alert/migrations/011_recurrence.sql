-- R18: a rule version fixes its recurrence window W, and every round freezes
-- the rule version, semantic epoch and W it was opened with. A new incident may
-- therefore share the old candidate identity with an earlier one; identity is
-- no longer unique and must be looked up together with rule/semantic version.
ALTER TABLE incidents
 ADD COLUMN rule_version int NOT NULL DEFAULT 1,
 ADD COLUMN semantic_version int NOT NULL DEFAULT 1,
 ADD COLUMN semantic_hash text NOT NULL DEFAULT '';
ALTER TABLE episodes
 ADD COLUMN rule_version int NOT NULL DEFAULT 1,
 ADD COLUMN semantic_version int NOT NULL DEFAULT 1,
 ADD COLUMN semantic_hash text NOT NULL DEFAULT '',
 ADD COLUMN recurrence_window_seconds int NOT NULL DEFAULT 86400;
ALTER TABLE episodes
 ADD CONSTRAINT episodes_recurrence_window_nonnegative CHECK (recurrence_window_seconds >= 0);
ALTER TABLE incidents DROP CONSTRAINT IF EXISTS incidents_identity_key;
CREATE INDEX incident_recurrence_lookup ON incidents(identity, rule_id, semantic_version, created_at, id);

-- Legacy rule versions did not carry a window. Freeze the recommended 24h
-- default (and semantic epoch 1) so an unchanged old rule can be associated
-- deterministically without rewriting any existing episode timestamps/state.
UPDATE records
 SET data = data || '{"recurrence_window_seconds":86400}'::jsonb
 WHERE kind='rule' AND NOT (data ? 'recurrence_window_seconds');
UPDATE records
 SET data = data || '{"semantic_version":1}'::jsonb
 WHERE kind='rule' AND NOT (data ? 'semantic_version');

-- Legacy incidents/rounds inherit their rule's current version and window. The
-- existing since/recovered_at/count/snapshots are left untouched.
UPDATE incidents i
 SET rule_version = coalesce(r.revision, 1),
     semantic_version = CASE
      WHEN (r.data->>'semantic_version') ~ '^[0-9]{1,9}$' AND (r.data->>'semantic_version')::bigint >= 1
      THEN (r.data->>'semantic_version')::int ELSE 1 END,
     semantic_hash = ''
 FROM records r
 WHERE r.id = i.rule_id;

UPDATE episodes e
 SET rule_version = i.rule_version,
     semantic_version = i.semantic_version,
     recurrence_window_seconds = CASE
      WHEN (r.data->>'recurrence_window_seconds') ~ '^[0-9]{1,9}$'
      THEN least((r.data->>'recurrence_window_seconds')::bigint, 31622400)::int ELSE 86400 END
 FROM incidents i JOIN records r ON r.id = i.rule_id
 WHERE e.incident_id = i.id;
