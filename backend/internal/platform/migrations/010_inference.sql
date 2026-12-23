CREATE TABLE inference_profiles (
 owner_id text REFERENCES users, name text NOT NULL, provider text NOT NULL,
 endpoint text NOT NULL, model text NOT NULL, secret bytea NOT NULL,
 timeout_seconds int NOT NULL, max_tokens int NOT NULL, selected boolean NOT NULL,
 PRIMARY KEY(owner_id,name)
);
CREATE UNIQUE INDEX inference_default ON inference_profiles(owner_id) WHERE selected;
