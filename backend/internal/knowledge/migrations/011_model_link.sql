-- Each change appends a new revision. A detached link is also a revision.
-- No model endpoint, authentication material, or copy of the platform model.
CREATE TABLE library_model_versions (
 library_id text NOT NULL REFERENCES records(id), revision int NOT NULL CHECK(revision > 0),
 group_id text NOT NULL, model_id text NOT NULL, model_version int NOT NULL,
 enabled boolean NOT NULL, features text[] NOT NULL, actor text NOT NULL,
 changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY (library_id, revision),
 CHECK ((model_id='' AND model_version=0 AND NOT enabled AND cardinality(features)=0)
     OR (model_id<>'' AND model_version>0 AND cardinality(features)>0)),
 CHECK (features <@ ARRAY['deep_search','qa','summary']::text[])
);
