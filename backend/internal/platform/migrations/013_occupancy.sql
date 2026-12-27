-- R06/R11/R16: platform-scoped write/read occupancy, unknown state and two-person closure.
CREATE TABLE occupancies (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,
 module text NOT NULL,
 job_id text NOT NULL,
 delegation_id text NOT NULL REFERENCES delegations(id),
 group_id text NOT NULL REFERENCES groups(id),
 request_id text NOT NULL DEFAULT '',
 mode text NOT NULL CHECK (mode IN ('read','write')),
 state text NOT NULL CHECK (state IN ('active','unknown','released')),
 generation bigint NOT NULL DEFAULT 1,
 lease_until timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 unknown_at timestamptz,
 unknown_reason text NOT NULL DEFAULT '',
 released_at timestamptz,
 resolve_reason text NOT NULL DEFAULT '',
 UNIQUE(module, job_id)
);
CREATE INDEX occupancy_by_state ON occupancies(state, lease_until);
CREATE TABLE occupancy_scope (
 occupancy_id text NOT NULL REFERENCES occupancies(id) ON DELETE CASCADE,
 scope text NOT NULL,
 mode text NOT NULL CHECK (mode IN ('read','write')),
 state text NOT NULL CHECK (state IN ('active','unknown','released')),
 PRIMARY KEY (occupancy_id, scope)
);
CREATE UNIQUE INDEX occupancy_single_write ON occupancy_scope(scope)
 WHERE mode='write' AND state IN ('active','unknown');
CREATE INDEX occupancy_scope_open ON occupancy_scope(scope, state);
CREATE TABLE unknown_reviews (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,
 case_kind text NOT NULL CHECK (case_kind IN ('occupancy','dispatch')),
 case_id text NOT NULL,
 module text NOT NULL,
 job_id text NOT NULL,
 status text NOT NULL CHECK (status IN ('pending','approved','rejected')),
 proposed_by text NOT NULL REFERENCES users(id),
 evidence text NOT NULL,
 proposed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 decided_by text REFERENCES users(id),
 decision_evidence text NOT NULL DEFAULT '',
 decision_note text NOT NULL DEFAULT '',
 decided_at timestamptz
);
CREATE UNIQUE INDEX unknown_review_one_pending ON unknown_reviews(case_kind, case_id) WHERE status='pending';
CREATE INDEX unknown_review_by_job ON unknown_reviews(module, job_id, proposed_at DESC);
