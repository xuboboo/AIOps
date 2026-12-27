package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
)

// safeSQLError removes the SQL text and any literal from PostgreSQL errors.
// Our role bootstrap statements contain generated passwords, so only the
// server's SQLSTATE and message are safe to print.
func safeSQLError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return fmt.Errorf("postgres sqlstate %s: %s", pgErr.Code, pgErr.Message)
	}
	return err
}

func execBootstrap(ctx context.Context, conn *pgx.Conn, label, statement string, args ...any) error {
	if _, err := conn.Exec(ctx, statement, args...); err != nil {
		return fmt.Errorf("%s: %w", label, safeSQLError(err))
	}
	return nil
}

func sqlLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func openBootstrap(ctx context.Context, root string) (*pgx.Conn, error) {
	// hba.conf keeps administrative access socket-local
	// (`local all postgres trust`) and rejects TCP for the postgres user.
	// postgres and init-db therefore share the pgsocket volume and connect as
	// the superuser over /var/run/postgresql; application roles still use
	// verify-full TLS over TCP. The hba rules remain identical to d0.py.
	_ = root
	cfg, err := pgx.ParseConfig("host=/var/run/postgresql port=5432 user=postgres dbname=postgres sslmode=disable connect_timeout=5")
	if err != nil {
		return nil, fmt.Errorf("parse database config: %w", err)
	}
	// Migrations and grants are multi-statement SQL scripts. The simple protocol
	// is required so PostgreSQL itself receives the exact script.
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	var last error
	for attempt := 0; attempt < 45; attempt++ {
		if ctx.Err() != nil {
			break
		}
		conn, err := pgx.ConnectConfig(ctx, cfg)
		if err == nil {
			var listen string
			err = conn.Ping(ctx)
			if err == nil {
				// The official entrypoint briefly starts a socket-only server
				// during initdb. Never run migrations against that instance:
				// the final server listens on TCP (non-empty listen_addresses).
				err = conn.QueryRow(ctx, "SELECT current_setting('listen_addresses')").Scan(&listen)
				if err == nil && strings.TrimSpace(listen) != "" {
					return conn, nil
				}
				if err == nil {
					err = errors.New("postgres is still in its temporary initialization phase")
				}
			}
			last = err
			_ = conn.Close(ctx)
		} else {
			last = err
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("database did not become available: %w", ctx.Err())
		case <-time.After(2 * time.Second):
		}
	}
	if last == nil {
		last = ctx.Err()
	}
	return nil, fmt.Errorf("postgres is not available for bootstrap (try again once it is healthy): %w", safeSQLError(last))
}

func moduleIDs(modules []catalogModule) []string {
	out := make([]string, 0, len(modules))
	for _, m := range modules {
		out = append(out, m.ID)
	}
	return out
}

// applyModule reproduces scripts/d0.py's migrate(name): roles and schema are
// created first, then every migration file is verified and applied inside one
// transaction under the per-module migration role, followed by grants.
func applyModule(ctx context.Context, conn *pgx.Conn, root, name string) error {
	if !moduleIDPattern.MatchString(name) {
		return fmt.Errorf("invalid schema %q", name)
	}
	readPwd := func(suffix string) (string, error) {
		b, err := os.ReadFile(filepath.Join(root, "install", name+suffix))
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	}
	runtimePwd, err := readPwd(".db")
	if err != nil {
		return fmt.Errorf("runtime secret for %s: %w", name, err)
	}
	migratorPwd, err := readPwd(".migration")
	if err != nil {
		return fmt.Errorf("migration secret for %s: %w", name, err)
	}
	if runtimePwd == "" || migratorPwd == "" {
		return fmt.Errorf("empty database secret for %s", name)
	}

	rolesSQL := fmt.Sprintf(`
DO $bootstrap$
BEGIN
 IF NOT EXISTS(SELECT 1 FROM pg_roles WHERE rolname='%[1]s_migration') THEN
  CREATE ROLE %[1]s_migration LOGIN PASSWORD %[2]s;
 END IF;
 IF NOT EXISTS(SELECT 1 FROM pg_roles WHERE rolname='%[1]s_app') THEN
  CREATE ROLE %[1]s_app LOGIN PASSWORD %[3]s;
 END IF;
END $bootstrap$;
ALTER ROLE %[1]s_migration PASSWORD %[2]s;
ALTER ROLE %[1]s_app PASSWORD %[3]s;
ALTER ROLE %[1]s_app SET search_path=%[1]s;
ALTER ROLE %[1]s_migration SET search_path=%[1]s;
ALTER ROLE %[1]s_app SET statement_timeout='15s';
ALTER ROLE %[1]s_app SET idle_in_transaction_session_timeout='30s';
CREATE SCHEMA IF NOT EXISTS %[1]s AUTHORIZATION %[1]s_migration;
REVOKE ALL ON SCHEMA %[1]s FROM PUBLIC;
GRANT USAGE ON SCHEMA %[1]s TO %[1]s_app;
SET ROLE %[1]s_migration;
SET search_path=%[1]s;
CREATE TABLE IF NOT EXISTS migrations(name text PRIMARY KEY, checksum text NOT NULL, applied_at timestamptz DEFAULT now());
RESET ROLE;
`, name, sqlLiteral(migratorPwd), sqlLiteral(runtimePwd))
	if err := execBootstrap(ctx, conn, "roles "+name, rolesSQL); err != nil {
		return err
	}

	migrations, err := migrationsFor(name)
	if err != nil {
		return fmt.Errorf("migrations %s: %w", name, err)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", name, safeSQLError(err))
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+name+"_migration; SET LOCAL search_path="+name+"; LOCK TABLE migrations IN EXCLUSIVE MODE;"); err != nil {
		return fmt.Errorf("lock migrations %s: %w", name, safeSQLError(err))
	}
	for _, mig := range migrations {
		var checksum string
		err := tx.QueryRow(ctx, "SELECT checksum FROM migrations WHERE name=$1", mig.Label).Scan(&checksum)
		switch {
		case err == nil:
			if checksum != mig.Sum {
				return fmt.Errorf("migration checksum mismatch %s", mig.Label)
			}
			continue
		case !errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("read migration state %s: %w", name, safeSQLError(err))
		}
		if _, err := tx.Exec(ctx, mig.SQL); err != nil {
			return fmt.Errorf("migration %s failed: %w", mig.Label, safeSQLError(err))
		}
		if _, err := tx.Exec(ctx, "INSERT INTO migrations(name,checksum) VALUES($1,$2)", mig.Label, mig.Sum); err != nil {
			return fmt.Errorf("record migration %s: %w", mig.Label, safeSQLError(err))
		}
	}
	grants := "RESET ROLE;\n" +
		"GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA " + name + " TO " + name + "_app;\n" +
		"GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA " + name + " TO " + name + "_app;\n" +
		"REVOKE INSERT,UPDATE,DELETE ON " + name + ".migrations FROM " + name + "_app;\n" +
		"SET LOCAL search_path=" + name + ";\n"
	if name == "platform" {
		// Deployment-owned tables; mirrors scripts/d0.py migration_sql().
		grants += `REVOKE INSERT,UPDATE,DELETE ON module_catalog,active_module_catalog,workload_secrets,dispatch_routes FROM platform_app;
REVOKE DELETE ON connection_target,connection_operations,ssh_attestations FROM platform_app;
REVOKE DELETE ON platform_business_audit,platform_settings,session_policy,module_delivery FROM platform_app;
REVOKE UPDATE ON platform_business_audit,platform_settings,session_policy FROM platform_app;
GRANT UPDATE(event_id) ON platform_business_audit TO platform_app;
`
	}
	if _, err := tx.Exec(ctx, grants); err != nil {
		return fmt.Errorf("grants %s: %w", name, safeSQLError(err))
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit migration %s: %w", name, safeSQLError(err))
	}
	return nil
}

func applyMigrations(ctx context.Context, conn *pgx.Conn, root string, modules []catalogModule) error {
	if err := execBootstrap(ctx, conn, "restrict public schema",
		"REVOKE CREATE ON SCHEMA public FROM PUBLIC; REVOKE TEMP ON DATABASE postgres FROM PUBLIC;"); err != nil {
		return err
	}
	schemas := append([]string{"platform"}, moduleIDs(modules)...)
	for _, name := range schemas {
		if err := applyModule(ctx, conn, root, name); err != nil {
			return err
		}
	}
	return nil
}

func seedAdministrator(ctx context.Context, conn *pgx.Conn, root string) error {
	var count int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM platform.users").Scan(&count); err != nil {
		return fmt.Errorf("count administrators: %w", safeSQLError(err))
	}
	if count > 0 {
		return nil
	}
	username, err := adminUsername()
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(filepath.Join(root, "install", "admin-password"))
	if err != nil {
		return fmt.Errorf("read initial administrator password file: %w", err)
	}
	password := strings.TrimSpace(string(raw))
	if password == "" {
		return errors.New("initial administrator password file is empty")
	}
	userID, err := os.ReadFile(filepath.Join(root, "install", "user"))
	if err != nil {
		return err
	}
	groupID, err := os.ReadFile(filepath.Join(root, "install", "group"))
	if err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return errors.New("hash initial administrator password failed")
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return safeSQLError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL search_path=platform"); err != nil {
		return safeSQLError(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO users(id,username,display_name,admin,password_hash,must_change_password)
		VALUES($1,$2,$3,true,$4,true)`, strings.TrimSpace(string(userID)), username, "系统管理员", string(hash)); err != nil {
		return fmt.Errorf("insert initial administrator: %w", safeSQLError(err))
	}
	if _, err := tx.Exec(ctx, `INSERT INTO groups(id,name,kind,protected) VALUES($1,'平台运维组','team',true)`, strings.TrimSpace(string(groupID))); err != nil {
		return fmt.Errorf("insert initial group: %w", safeSQLError(err))
	}
	if _, err := tx.Exec(ctx, `INSERT INTO access_member(group_id,user_id) VALUES($1,$2)`, strings.TrimSpace(string(groupID)), strings.TrimSpace(string(userID))); err != nil {
		return fmt.Errorf("insert initial membership: %w", safeSQLError(err))
	}
	if err := tx.Commit(ctx); err != nil {
		return safeSQLError(err)
	}
	fmt.Printf("deploy-init: seeded administrator %q with must_change_password=true; the initial password is only in %s\n",
		username, filepath.Join(root, "install", "admin-password"))
	return nil
}

type actorIdentity struct {
	Name        string
	Purpose     string
	Fingerprint string
	NotBefore   time.Time
	NotAfter    time.Time
}

func loadActorIdentity(root, name, purpose string) (actorIdentity, error) {
	if !moduleIDPattern.MatchString(strings.ReplaceAll(name, "-", "_")) && strings.ContainsAny(name, "/\\") {
		return actorIdentity{}, fmt.Errorf("unsafe actor name %q", name)
	}
	cert, err := parseCertFile(filepath.Join(root, name, "tls.crt"))
	if err != nil {
		return actorIdentity{}, fmt.Errorf("read certificate for %s: %w", name, err)
	}
	sum := sha256.Sum256(cert.Raw)
	return actorIdentity{
		Name: name, Purpose: purpose, Fingerprint: hex.EncodeToString(sum[:]),
		NotBefore: cert.NotBefore.UTC(), NotAfter: cert.NotAfter.UTC(),
	}, nil
}

// seedIdentities registers gateway + every module + the enabled execution
// workers, and inserts the deployment-owned dispatch routes, in one transaction.
func seedIdentities(ctx context.Context, conn *pgx.Conn, root string, modules []catalogModule) error {
	groupID, err := os.ReadFile(filepath.Join(root, "install", "group"))
	if err != nil {
		return err
	}
	var actors []actorIdentity
	gateway, err := loadActorIdentity(root, "gateway", "gateway")
	if err != nil {
		return err
	}
	actors = append(actors, gateway)
	for _, id := range moduleIDs(modules) {
		actor, err := loadActorIdentity(root, id, "api")
		if err != nil {
			return err
		}
		actors = append(actors, actor)
	}
	for _, policy := range RunnerPolicies {
		actor, err := loadActorIdentity(root, policy.Worker, policy.Pool)
		if err != nil {
			return err
		}
		actors = append(actors, actor)
	}

	tx, err := conn.Begin(ctx)
	if err != nil {
		return safeSQLError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL search_path=platform"); err != nil {
		return safeSQLError(err)
	}
	for _, actor := range actors {
		if _, err := tx.Exec(ctx,
			`INSERT INTO services(id,name,group_id,purpose) VALUES($1,$2,$3,$4) ON CONFLICT(name) DO NOTHING`,
			uuid.NewString(), actor.Name, strings.TrimSpace(string(groupID)), actor.Purpose); err != nil {
			return fmt.Errorf("register service %s: %w", actor.Name, safeSQLError(err))
		}
		if _, err := tx.Exec(ctx, `INSERT INTO service_identities(service_id,cert_fingerprint,cert_subject,not_before,expires_at)
			SELECT id,$1,$2,$3,$4 FROM services s WHERE name=$5
			AND NOT EXISTS(SELECT 1 FROM service_identities i WHERE i.service_id=s.id)`,
			actor.Fingerprint, actor.Name, actor.NotBefore, actor.NotAfter, actor.Name); err != nil {
			return fmt.Errorf("register identity %s: %w", actor.Name, safeSQLError(err))
		}
	}
	for _, policy := range RunnerPolicies {
		for _, route := range policy.Routes {
			if _, err := tx.Exec(ctx, `INSERT INTO dispatch_routes(service_id,pool,capability,target_permission)
				SELECT id,$1,$2,$3 FROM services WHERE name=$4
				ON CONFLICT(service_id,pool,capability) DO NOTHING`,
				policy.Pool, route[0], route[1], policy.Module); err != nil {
				return fmt.Errorf("register dispatch route for %s: %w", policy.Worker, safeSQLError(err))
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return safeSQLError(err)
	}
	fmt.Printf("deploy-init: registered %d service identities and %d dispatch routes\n", len(actors), dispatchRouteCount())
	return nil
}

func dispatchRouteCount() int {
	n := 0
	for _, policy := range RunnerPolicies {
		n += len(policy.Routes)
	}
	return n
}

// publishCatalog mirrors scripts/catalog.py publish_sql(): it publishes the
// complete, validated deployment catalog and removes grants of permissions that
// are no longer part of the installed modules. Runtime roles cannot write the
// catalog tables themselves.
func publishCatalog(ctx context.Context, conn *pgx.Conn, modules []catalogModule) error {
	raw, err := catalogJSON(modules)
	if err != nil {
		return err
	}
	var expected int64
	if err := conn.QueryRow(ctx, "SELECT version FROM platform.active_module_catalog").Scan(&expected); err != nil {
		return fmt.Errorf("read active catalog revision: %w", safeSQLError(err))
	}
	if expected <= 0 {
		return errors.New("invalid active catalog revision")
	}
	body := strings.ReplaceAll(string(raw), "'", "''")
	sql := fmt.Sprintf(`
BEGIN;
SET LOCAL search_path=platform;
LOCK TABLE module_catalog IN EXCLUSIVE MODE;
DO $publish$
DECLARE current_version bigint; desired jsonb := '%s'::jsonb;
BEGIN
   SELECT max(version) INTO current_version FROM module_catalog;
   IF current_version <> %d THEN RAISE EXCEPTION 'catalog version conflict'; END IF;
   IF desired = (SELECT manifest FROM active_module_catalog) THEN RETURN; END IF;
   INSERT INTO module_catalog VALUES (current_version+1, desired, now());
   INSERT INTO module_state(module) SELECT m->>'id' FROM jsonb_array_elements(desired) m ON CONFLICT DO NOTHING;
   CREATE TEMP TABLE retained ON COMMIT DROP AS
     SELECT jsonb_array_elements_text(m->'permissions') AS permission FROM jsonb_array_elements(desired) m WHERE (m->>'installed')::boolean;
   DELETE FROM bindings WHERE role_id IN
     (SELECT id FROM roles WHERE name LIKE 'initial:%%' AND NOT EXISTS(SELECT 1 FROM retained WHERE permission=ANY(permissions)));
   DELETE FROM initial_policy p WHERE NOT EXISTS(SELECT 1 FROM retained r WHERE r.permission=p.permission);
   UPDATE roles SET permissions=ARRAY(SELECT p FROM unnest(permissions) p WHERE p LIKE 'platform.%%' OR p IN (SELECT permission FROM retained));
   UPDATE tokens SET revoked_at=now() WHERE permission NOT LIKE 'platform.%%' AND permission NOT IN (SELECT permission FROM retained) AND revoked_at IS NULL;
   UPDATE delegations d SET revoked_at=now() WHERE revoked_at IS NULL AND EXISTS
      (SELECT 1 FROM jsonb_array_elements(d.items) it WHERE it->>'permission' NOT IN (SELECT permission FROM retained));
END $publish$;
COMMIT;
`, body, expected)
	if err := execBootstrap(ctx, conn, "publish module catalog", sql); err != nil {
		return err
	}
	return nil
}

type storageCredential struct {
	Endpoint string `json:"endpoint"`
	Bucket   string `json:"bucket"`
	Access   string `json:"access"`
	Secret   string `json:"secret"`
}

type brokerCredential struct {
	Endpoint string `json:"endpoint"`
	Vhost    string `json:"vhost"`
	User     string `json:"user"`
	Password string `json:"password"`
}

func sealSecret(vaultKey []byte, identifier string, value []byte) ([]byte, error) {
	block, err := aes.NewCipher(vaultKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce, err := randomBytes(gcm.NonceSize())
	if err != nil {
		return nil, err
	}
	sealed := gcm.Seal(nonce, nonce, value, []byte(identifier))
	return sealed, nil
}

func readSecretTrim(root, name string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

// escrowCredentials reproduces scripts/shared.py escrow(): per-workload S3 and
// AMQPS credentials are stored encrypted as workload_secrets. The versioning
// and sealing (AES-GCM, AAD = "<service>/<purpose>") stay compatible with the
// platform's workload resolver.
func escrowCredentials(ctx context.Context, conn *pgx.Conn, root string) error {
	vaultKey, err := os.ReadFile(filepath.Join(root, "platform", "vault_key"))
	if err != nil {
		return fmt.Errorf("read vault key: %w", err)
	}
	if len(vaultKey) != 32 {
		return errors.New("platform/vault_key must be 32 bytes")
	}
	actorSet := map[string]bool{"platform": true, "gateway": true}
	for _, name := range BusinessModules {
		actorSet[name] = true
	}
	for _, name := range []string{"ops-worker", "build-runner", "release-runner", "session-gateway"} {
		actorSet[name] = true
	}

	tx, err := conn.Begin(ctx)
	if err != nil {
		return safeSQLError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL search_path=platform"); err != nil {
		return safeSQLError(err)
	}
	retired := make([]string, 0, len(RetiredStore))
	for _, name := range RetiredStore {
		retired = append(retired, sqlLiteral(name))
	}
	if _, err := tx.Exec(ctx, "DELETE FROM workload_secrets WHERE purpose='storage' AND service IN ("+strings.Join(retired, ",")+")"); err != nil {
		return fmt.Errorf("clean retired storage escrow: %w", safeSQLError(err))
	}

	insert := func(service, purpose, identifier, payload string) error {
		sealed, err := sealSecret(vaultKey, identifier, []byte(payload))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO workload_secrets(service,purpose,cipher) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, service, purpose, sealed)
		if err != nil {
			return fmt.Errorf("escrow %s/%s: %w", service, purpose, safeSQLError(err))
		}
		return nil
	}

	storageCount, brokerCount := 0, 0
	for _, name := range StoreModules {
		if !actorSet[name] {
			continue
		}
		secret, err := readSecretTrim(root, "install/storage-"+name)
		if err != nil {
			return fmt.Errorf("storage credential for %s: %w", name, err)
		}
		value, err := json.Marshal(storageCredential{
			Endpoint: "minio:9000", Bucket: "aiops-" + name, Access: "app-" + name, Secret: secret,
		})
		if err != nil {
			return err
		}
		if err := insert(name, "storage", name+"/storage", string(value)); err != nil {
			return err
		}
		storageCount++
	}
	for _, name := range brokerUsers() {
		if !actorSet[name] {
			continue
		}
		secret, err := readSecretTrim(root, "install/amqp-"+name)
		if err != nil {
			return fmt.Errorf("AMQP credential for %s: %w", name, err)
		}
		value, err := json.Marshal(brokerCredential{
			Endpoint: "rabbitmq:5671", Vhost: "aiops", User: name, Password: secret,
		})
		if err != nil {
			return err
		}
		if err := insert(name, "broker", name+"/broker", string(value)); err != nil {
			return err
		}
		brokerCount++
	}
	if err := tx.Commit(ctx); err != nil {
		return safeSQLError(err)
	}
	fmt.Printf("deploy-init: escrowed %d storage and %d broker workload identities\n", storageCount, brokerCount)
	return nil
}

// runDatabase is the one-shot `init-db` job: it runs after PostgreSQL is
// healthy, applies pending migrations from scratch or an older deployment,
// seeds only an empty installation and keeps its escrowed workload credentials
// in sync. It is safe to run on every `docker compose up`.
func runDatabase(root string) error {
	modules, err := loadCatalog()
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	conn, err := openBootstrap(ctx, root)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.Background()) }()

	if err := applyMigrations(ctx, conn, root, modules); err != nil {
		return err
	}
	if err := seedAdministrator(ctx, conn, root); err != nil {
		return err
	}
	if err := seedIdentities(ctx, conn, root, modules); err != nil {
		return err
	}
	if err := publishCatalog(ctx, conn, modules); err != nil {
		return err
	}
	if err := escrowCredentials(ctx, conn, root); err != nil {
		return err
	}
	fmt.Printf("deploy-init: database ready (modules=%d, migrations and catalog are current; no sample data written)\n", len(modules))
	return nil
}
