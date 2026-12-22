-- Deployment-owned allowlist. No handler accepts an arbitrary URL, header,
-- scheme or authentication mechanism from the application caller.
CREATE TABLE connection_operations(
 target_id text NOT NULL REFERENCES connection_target, module text NOT NULL,
 operation text NOT NULL CHECK(operation ~ '^[a-z][a-z0-9_]{0,47}$'),
 verb text NOT NULL CHECK(verb IN ('GET','POST')), path text NOT NULL CHECK(path ~ '^/[a-zA-Z0-9._/-]+$'),
 content_type text NOT NULL CHECK(content_type IN ('application/json','application/x-www-form-urlencoded','application/x-protobuf')),
 auth text NOT NULL CHECK(auth IN ('bearer','basic','signoz')),
 required_token text NOT NULL DEFAULT '',enabled boolean NOT NULL DEFAULT true,
 PRIMARY KEY(target_id,module,operation)
);
CREATE TABLE connection_locks(
 service_id text NOT NULL REFERENCES services,resource_id text NOT NULL REFERENCES resources,
 connection_id text NOT NULL,consumer text NOT NULL,PRIMARY KEY(service_id,resource_id,connection_id),
 FOREIGN KEY(connection_id,consumer) REFERENCES connection_refs
);
