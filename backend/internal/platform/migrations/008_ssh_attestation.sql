-- A deployment operator verifies the test host out of band, including forced
-- command restrictions on the remote account. The web application has no grant
-- to create or change these records.
CREATE TABLE ssh_attestations(
 server_id text NOT NULL REFERENCES resources,
 account_id text NOT NULL REFERENCES resources,
 issuer text NOT NULL REFERENCES services, executor text NOT NULL REFERENCES services,
 server_action text NOT NULL, account_action text NOT NULL, pool text NOT NULL,
 address inet NOT NULL, port int NOT NULL CHECK(port BETWEEN 1 AND 65535),
 region text NOT NULL, host_key text NOT NULL, username text NOT NULL, principal text NOT NULL UNIQUE,
 credential_id text NOT NULL REFERENCES credentials, credential_version int NOT NULL, reference_consumer text NOT NULL,
 generation int NOT NULL DEFAULT 1, verified_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 expires_at timestamptz NOT NULL, enabled boolean NOT NULL DEFAULT true,
 PRIMARY KEY(server_id,account_id,issuer),UNIQUE(credential_id)
);
