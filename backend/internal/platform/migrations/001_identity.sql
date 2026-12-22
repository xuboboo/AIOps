-- Migration role and runtime role are distinct. search_path is this schema only.
CREATE TABLE company (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 name text NOT NULL, logo text NOT NULL DEFAULT '', timezone text NOT NULL DEFAULT 'Asia/Shanghai',
 description text NOT NULL DEFAULT '', version bigint NOT NULL DEFAULT 1
);
INSERT INTO company(name) VALUES ('我的组织');
CREATE TABLE users (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text, username text NOT NULL UNIQUE,
 display_name text NOT NULL, password_hash text NOT NULL, admin boolean NOT NULL DEFAULT false,
 enabled boolean NOT NULL DEFAULT true, contact text NOT NULL DEFAULT '', failed integer NOT NULL DEFAULT 0,
 locked_until timestamptz, created_at timestamptz NOT NULL DEFAULT now(), last_login timestamptz,
 prefs jsonb NOT NULL DEFAULT '{}'
);
CREATE TABLE groups (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,name text NOT NULL UNIQUE,
 kind text NOT NULL CHECK(kind IN ('department','project','team')),
 leader text REFERENCES users, enabled boolean NOT NULL DEFAULT true,
 protected boolean NOT NULL DEFAULT false, description text NOT NULL DEFAULT ''
);
CREATE TABLE access_member (
 group_id text NOT NULL REFERENCES groups, user_id text NOT NULL REFERENCES users,
 PRIMARY KEY(group_id,user_id)
);
CREATE INDEX member_by_user ON access_member(user_id);
CREATE TABLE sessions (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text, user_id text NOT NULL REFERENCES users,
 access_hash text NOT NULL UNIQUE, refresh_hash text NOT NULL UNIQUE,
 issued_at timestamptz NOT NULL DEFAULT now(), access_until timestamptz NOT NULL,
 refresh_until timestamptz NOT NULL, revoked_at timestamptz
);
CREATE TABLE platform_settings (
 version bigint PRIMARY KEY, body jsonb NOT NULL, updated_by text NOT NULL, changed_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO platform_settings(version,body,updated_by) VALUES(1,
 '{"title":"AIOps","language":"zh-CN","home":"/","base_url":"https://localhost","help_url":"","copyright":"","favicon":"","login_background":"","maintenance":false,"maintenance_message":"平台维护中，请稍后再试"}','installer');
CREATE TABLE session_policy (
 version bigint PRIMARY KEY, access_minutes int NOT NULL CHECK(access_minutes BETWEEN 5 AND 1440),
 refresh_days int NOT NULL CHECK(refresh_days BETWEEN 1 AND 30),
 updated_by text NOT NULL, changed_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO session_policy VALUES(1,30,7,'installer',now());
CREATE TABLE module_catalog (
 version bigint PRIMARY KEY, manifest jsonb NOT NULL, installed_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO module_catalog(version,manifest) VALUES(1,'[]');
CREATE VIEW active_module_catalog AS SELECT * FROM module_catalog ORDER BY version DESC LIMIT 1;
CREATE TABLE module_state (module text PRIMARY KEY, enabled boolean NOT NULL DEFAULT true);
CREATE VIEW available_modules AS SELECT m->>'id' id, m manifest, s.enabled AND (m->>'installed')::boolean enabled
 FROM active_module_catalog a CROSS JOIN LATERAL jsonb_array_elements(a.manifest) AS m JOIN module_state s ON s.module=m->>'id';
CREATE VIEW active_permission AS
 SELECT unnest(ARRAY['platform.group.read','platform.group.update','platform.audit.read','platform.node.read','platform.connection.read']) permission
 UNION ALL SELECT jsonb_array_elements_text(manifest->'permissions') FROM available_modules WHERE enabled;
CREATE TABLE roles (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text, name text NOT NULL UNIQUE, permissions text[] NOT NULL,
 builtin boolean NOT NULL DEFAULT false, description text NOT NULL DEFAULT ''
);
INSERT INTO roles(name,permissions,builtin,description) VALUES
 ('超级管理员','{}',true,'受保护的初始化身份，不能通过角色分配'),
 ('普通员工','{platform.group.read}',true,'基础使用，不含业务权限'),
 ('部门负责人','{platform.group.read}',true,'部门成员管理由负责人关系决定'),
 ('项目负责人','{platform.group.read}',true,'项目成员管理由负责人关系决定'),
 ('运维管理员','{platform.node.read,platform.connection.read}',true,'运维资源按精确范围另行授权');
CREATE TABLE bindings (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text, group_id text NOT NULL REFERENCES groups,
 role_id text NOT NULL REFERENCES roles ON DELETE CASCADE, resource_type text NOT NULL, resource_id text NOT NULL,
 CHECK(resource_id NOT IN ('*','')), UNIQUE(group_id,role_id,resource_type,resource_id)
);
CREATE INDEX by_resource ON bindings(resource_type,resource_id);
CREATE TABLE initial_policy (permission text PRIMARY KEY,enabled boolean NOT NULL);
CREATE TABLE services (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text, name text NOT NULL UNIQUE, group_id text NOT NULL REFERENCES groups,
 enabled boolean NOT NULL DEFAULT true, purpose text NOT NULL DEFAULT 'api'
);
CREATE TABLE service_group_scope (
 service_id text NOT NULL REFERENCES services, group_id text NOT NULL REFERENCES groups,
 PRIMARY KEY(service_id,group_id)
);
CREATE VIEW service_groups AS SELECT id service_id, group_id FROM services WHERE enabled UNION
 SELECT s.id, sc.group_id FROM services s JOIN service_group_scope sc ON sc.service_id=s.id WHERE s.enabled;
CREATE TABLE service_identities (
 service_id text NOT NULL REFERENCES services, cert_fingerprint text PRIMARY KEY CHECK(length(cert_fingerprint)=64),
 cert_subject text NOT NULL, not_before timestamptz NOT NULL, expires_at timestamptz NOT NULL,
 revoked_at timestamptz
);
CREATE UNIQUE INDEX live_cert ON service_identities(service_id) WHERE revoked_at IS NULL;
CREATE TABLE resources (
 id text PRIMARY KEY, module text NOT NULL, resource_type text NOT NULL,
 group_id text NOT NULL REFERENCES groups, creator text NOT NULL REFERENCES users,
 service_id text NOT NULL REFERENCES services, state text NOT NULL CHECK(state IN ('pending','active','retired')),
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE VIEW effective_access AS
 SELECT DISTINCT am.user_id,b.group_id,p.permission,b.resource_type,b.resource_id
 FROM access_member am JOIN groups g ON am.group_id=g.id AND g.enabled
 JOIN users u ON u.id=am.user_id AND u.enabled
 JOIN bindings b ON b.group_id=g.id JOIN roles r ON r.id=b.role_id
 JOIN active_permission p ON p.permission=ANY(r.permissions)
 WHERE (b.resource_type='group' AND EXISTS(SELECT 1 FROM groups i WHERE i.id=b.resource_id AND i.enabled))
 OR EXISTS(SELECT 1 FROM resources x WHERE x.id=b.resource_id AND x.resource_type=b.resource_type AND x.state='active');
CREATE TABLE tokens (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text, name text NOT NULL, owner_id text NOT NULL REFERENCES users,
 service_id text REFERENCES services, hash text NOT NULL UNIQUE, permission text NOT NULL,
 resource_type text NOT NULL, resource_id text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
 expires_at timestamptz NOT NULL, revoked_at timestamptz
);
CREATE TABLE token_usage (token_id text REFERENCES tokens, occurred_at timestamptz DEFAULT now(),request_id text,allowed boolean);
CREATE TABLE delegations (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text, service_id text NOT NULL REFERENCES services,
 cert_fingerprint text NOT NULL REFERENCES service_identities, subject text NOT NULL REFERENCES users,
 session_id text NOT NULL REFERENCES sessions, group_id text NOT NULL REFERENCES groups, job_id text NOT NULL,
 template_version text NOT NULL, items jsonb NOT NULL, request_id text NOT NULL,
 issued_at timestamptz NOT NULL DEFAULT now(),expires_at timestamptz NOT NULL, revoked_at timestamptz,
 UNIQUE(service_id,job_id)
);
CREATE TABLE resource_tickets (
 hash text PRIMARY KEY, delegation_id text NOT NULL REFERENCES delegations, target jsonb NOT NULL,
 audience text NOT NULL REFERENCES services, fingerprint text NOT NULL REFERENCES service_identities,expires_at timestamptz NOT NULL
);
CREATE TABLE platform_business_audit (
 event_id text PRIMARY KEY DEFAULT gen_random_uuid()::text, occurred_at timestamptz NOT NULL DEFAULT now(),
 received_at timestamptz NOT NULL DEFAULT now(), request_id text NOT NULL, module text NOT NULL,
 service_id text NOT NULL DEFAULT '', actor text NOT NULL, action text NOT NULL, resource_type text NOT NULL,
 resource_id text NOT NULL, result text NOT NULL CHECK(result IN ('allowed','denied','failed')),
 delegation_id text NOT NULL DEFAULT '', diff jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX audit_trace ON platform_business_audit(request_id);
CREATE INDEX audit_time ON platform_business_audit(occurred_at DESC);
CREATE TABLE credentials (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text, group_id text NOT NULL REFERENCES groups, name text NOT NULL,
 kind text NOT NULL, version int NOT NULL DEFAULT 1, cipher bytea NOT NULL,
 expires_at timestamptz NOT NULL, revoked_at timestamptz, updated_at timestamptz DEFAULT now(), UNIQUE(group_id,name,kind)
);
CREATE TABLE credential_references (
 credential_id text NOT NULL REFERENCES credentials, service_id text NOT NULL REFERENCES services, consumer text NOT NULL,
 PRIMARY KEY(credential_id,service_id,consumer)
);
CREATE TABLE connection_target (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text, name text NOT NULL UNIQUE, provider text NOT NULL DEFAULT 'postgres',
 host text NOT NULL,port int NOT NULL CHECK(port BETWEEN 1 AND 65535),dbname text,login text,
 health_path text NOT NULL DEFAULT '/',credential_id text NOT NULL REFERENCES credentials,ca_pem text NOT NULL,
 backend_id text UNIQUE, enabled boolean NOT NULL DEFAULT true
);
CREATE TABLE connections (
 id text PRIMARY KEY DEFAULT gen_random_uuid()::text,name text NOT NULL UNIQUE, category text NOT NULL,
 target_id text NOT NULL UNIQUE REFERENCES connection_target, enabled boolean NOT NULL DEFAULT true,
 healthy boolean, tested_at timestamptz, tested_version int, description text NOT NULL DEFAULT ''
);
CREATE TABLE connection_refs(connection_id text REFERENCES connections,consumer text,PRIMARY KEY(connection_id,consumer));
CREATE TABLE leases(
 hash text PRIMARY KEY, connection_id text REFERENCES connections,consumer text NOT NULL,subject text NOT NULL,
 cert_fingerprint text NOT NULL, session_id text NOT NULL, delegation_id text NOT NULL DEFAULT '',version int NOT NULL,
 issued_at timestamptz NOT NULL DEFAULT now(),expires_at timestamptz NOT NULL, revoked_at timestamptz
);
CREATE TABLE model_versions(
 model_id text NOT NULL,version int NOT NULL,connection_id text REFERENCES connections,
 name text NOT NULL,kind text NOT NULL, max_context int NOT NULL,max_output int NOT NULL,
 input_price numeric,output_price numeric,enabled boolean NOT NULL,effective_at timestamptz DEFAULT now(), PRIMARY KEY(model_id,version)
);
CREATE TABLE workload_secrets (
 service text NOT NULL, purpose text NOT NULL, cipher bytea NOT NULL, version int NOT NULL DEFAULT 1, PRIMARY KEY(service,purpose)
);
CREATE TABLE execution_nodes (
 id text PRIMARY KEY, service_id text NOT NULL UNIQUE REFERENCES services, name text NOT NULL, pool text NOT NULL,
 region text NOT NULL, capabilities text[] NOT NULL, targets text[] NOT NULL, capacity int NOT NULL CHECK(capacity BETWEEN 1 AND 128),
 enabled boolean NOT NULL DEFAULT false, heartbeat timestamptz, version text NOT NULL DEFAULT '', os text, arch text,tools jsonb NOT NULL DEFAULT '{}'
);
CREATE TABLE dispatch (
 module text NOT NULL, job_id text NOT NULL, delegation_id text NOT NULL REFERENCES delegations,
 node_id text NOT NULL REFERENCES execution_nodes,pool text NOT NULL,snapshot jsonb NOT NULL,state text NOT NULL,
 request_id text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(module,job_id)
);
