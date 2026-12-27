-- Real Git repositories carry a source archive and typed build inputs.
ALTER TABLE builds ADD COLUMN source_kind text NOT NULL DEFAULT 'single';
ALTER TABLE builds ADD COLUMN inputs jsonb NOT NULL DEFAULT '{}'::jsonb;
