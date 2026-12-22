CREATE TABLE hook_keys(
 credential_id text NOT NULL UNIQUE,service_id text NOT NULL,consumer text NOT NULL,
 method text NOT NULL CHECK(method IN ('bearer','hmac','timestamp_hmac')),
 PRIMARY KEY(service_id,consumer),
 FOREIGN KEY(credential_id,service_id,consumer) REFERENCES credential_references
);
