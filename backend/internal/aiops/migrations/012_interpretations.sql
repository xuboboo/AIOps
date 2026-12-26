-- What a model was allowed to say about one investigation: one of the
-- predetermined readings and citations of that run's own evidence. The raw
-- answer is never stored.
CREATE TABLE model_interpretations(
 call_id text PRIMARY KEY REFERENCES model_attempts ON DELETE CASCADE,
 analysis_id text NOT NULL REFERENCES analysis_run ON DELETE CASCADE,
 code text NOT NULL,evidence text[] NOT NULL,at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX interpretation_run ON model_interpretations(analysis_id,at DESC);
