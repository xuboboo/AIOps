package main

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogAssetsMatchTrustedServices(t *testing.T) {
	modules, err := loadCatalog()
	if err != nil {
		t.Fatalf("loadCatalog: %v", err)
	}
	if len(modules) != len(BusinessModules) {
		t.Fatalf("got %d modules, want %d", len(modules), len(BusinessModules))
	}
	for i := 1; i < len(modules); i++ {
		if modules[i-1].ID >= modules[i].ID {
			t.Fatalf("catalog is not sorted by id: %s before %s", modules[i-1].ID, modules[i].ID)
		}
	}
	raw, err := catalogJSON(modules)
	if err != nil {
		t.Fatalf("catalogJSON: %v", err)
	}
	var parsed []map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("catalog JSON invalid: %v", err)
	}
	if len(parsed) != len(modules) || parsed[0]["id"] != "aiops" {
		t.Fatalf("unexpected catalog JSON content")
	}
}

func TestMigrationsForEachSchema(t *testing.T) {
	for _, name := range append([]string{"platform"}, BusinessModules...) {
		files, err := migrationsFor(name)
		if err != nil {
			t.Fatalf("migrationsFor(%s): %v", name, err)
		}
		if len(files) == 0 {
			t.Fatalf("schema %s has no embedded migrations", name)
		}
		seen := map[string]bool{}
		firstWeb := -1
		firstInternal := len(files) + 1
		for i, f := range files {
			if seen[f.Label] {
				t.Fatalf("duplicate migration label %s", f.Label)
			}
			seen[f.Label] = true
			if len(f.Sum) != 64 || len(f.SQL) == 0 {
				t.Fatalf("invalid migration %s", f.Label)
			}
			if strings.HasPrefix(f.Label, "pkg/web/migrations/") && firstWeb < 0 {
				firstWeb = i
			}
			if strings.HasPrefix(f.Label, "internal/"+name+"/migrations/") && firstInternal > len(files) {
				firstInternal = i
			}
			if strings.HasPrefix(f.Label, "internal/") && !strings.HasPrefix(f.Label, "internal/"+name+"/") {
				t.Fatalf("schema %s embeds foreign migration %s", name, f.Label)
			}
		}
		if firstWeb < 0 || firstInternal > len(files) {
			t.Fatalf("schema %s misses one migration base", name)
		}
		if firstWeb > firstInternal {
			t.Fatalf("schema %s does not apply pkg/web migrations first", name)
		}
	}
}

func TestRunSecretsReusesAndGenerates(t *testing.T) {
	root := t.TempDir()
	const initial = "Initial-Passw0rd-For-Test!"
	t.Setenv("ADMIN_INITIAL_PASSWORD", initial)
	t.Setenv("ADMIN_USERNAME", "admin")
	if err := runSecrets(root); err != nil {
		t.Fatalf("runSecrets: %v", err)
	}
	// Second run must be idempotent and never rotate secrets.
	before, err := os.ReadFile(filepath.Join(root, "platform", "vault_key"))
	if err != nil || len(before) != 32 {
		t.Fatalf("vault key: %v, %d bytes", err, len(before))
	}
	admin1, _ := os.ReadFile(filepath.Join(root, "install", "admin-password"))
	dsn1, _ := os.ReadFile(filepath.Join(root, "platform", "db_runtime"))
	defs1, _ := os.ReadFile(filepath.Join(root, "rabbitmq", "definitions.json"))
	if err := runSecrets(root); err != nil {
		t.Fatalf("second runSecrets: %v", err)
	}
	after, _ := os.ReadFile(filepath.Join(root, "platform", "vault_key"))
	admin2, _ := os.ReadFile(filepath.Join(root, "install", "admin-password"))
	dsn2, _ := os.ReadFile(filepath.Join(root, "platform", "db_runtime"))
	defs2, _ := os.ReadFile(filepath.Join(root, "rabbitmq", "definitions.json"))
	if string(before) != string(after) || string(admin1) != string(admin2) || string(dsn1) != string(dsn2) || string(defs1) != string(defs2) {
		t.Fatal("re-running secrets rotated or changed existing material")
	}
	if string(admin1) != initial {
		t.Fatalf("admin password file did not keep the supplied value")
	}
	if !strings.Contains(string(dsn1), "postgres://platform_app:") ||
		!strings.Contains(string(dsn1), "@postgres:5432/postgres?sslmode=verify-full&sslrootcert=/run/secrets/ca.crt&connect_timeout=4") {
		t.Fatalf("unexpected runtime DSN shape")
	}
	for _, rel := range []string{
		"ca/tls.crt", "platform/vault_key", "platform/tls.crt", "platform/tls.key", "platform/ca.crt",
		"gateway/public.crt", "gateway/public.key", "postgres/password", "postgres/tls.crt",
		"minio/root-user", "minio/root-password", "minio/private.key", "minio/public.crt",
		"rabbitmq/rabbitmq.conf", "rabbitmq/definitions.json", "install/storage-knowledge",
		"install/amqp-platform", "install/amqp-ops-worker", "install/group",
		"bastion/db_runtime", "session-gateway/tls.crt",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			t.Errorf("missing generated secret %s: %v", rel, err)
		}
	}
	for _, rel := range []string{"install/amqp-knowledge", "install/storage-platform", "install/gateway.db"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			t.Errorf("unexpected credential file %s", rel)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "gateway", "db_runtime")); err == nil {
		t.Error("gateway must not receive a database DSN")
	}
}

func TestGeneratedCertificatesKeepSPIFFEIdentity(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ADMIN_INITIAL_PASSWORD", "Another-Test-Passw0rd!")
	if err := runSecrets(root); err != nil {
		t.Fatalf("runSecrets: %v", err)
	}
	ca := readCert(t, filepath.Join(root, "ca", "tls.crt"))
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	check := func(name string, exempt bool) {
		cert := readCert(t, filepath.Join(root, name, "tls.crt"))
		if _, err := cert.Verify(x509.VerifyOptions{Roots: pool, DNSName: name, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
			t.Errorf("%s certificate does not verify for DNS SAN %s: %v", name, name, err)
		}
		if exempt {
			if len(cert.URIs) != 0 {
				t.Errorf("%s must not carry a SPIFFE client identity", name)
			}
		} else {
			if len(cert.URIs) != 1 || cert.URIs[0].String() != "spiffe://aiops.local/module/"+name {
				t.Errorf("%s has unexpected SPIFFE URI", name)
			}
		}
	}
	for _, name := range []string{"gateway", "platform", "asset", "ops-worker", "build-runner", "release-runner", "session-gateway"} {
		check(name, false)
	}
	for _, name := range []string{"public", "postgres", "minio", "rabbitmq"} {
		check(name, true)
	}
	// The public certificate and the gateway public copy must be identical.
	pub, _ := os.ReadFile(filepath.Join(root, "public", "tls.crt"))
	gw, _ := os.ReadFile(filepath.Join(root, "gateway", "public.crt"))
	if string(pub) != string(gw) {
		t.Error("gateway/public.crt differs from public/tls.crt")
	}
}

func readCert(t *testing.T, path string) *x509.Certificate {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		t.Fatalf("%s is not PEM", path)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return cert
}

func TestRabbitDefinitionsMatchExistingACLs(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ADMIN_INITIAL_PASSWORD", "Another-Test-Passw0rd!")
	if err := runSecrets(root); err != nil {
		t.Fatalf("runSecrets: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "rabbitmq", "definitions.json"))
	if err != nil {
		t.Fatalf("read definitions: %v", err)
	}
	var defs rabbitDefinitions
	if err := json.Unmarshal(raw, &defs); err != nil {
		t.Fatalf("parse definitions: %v", err)
	}
	if len(defs.Vhosts) != 1 || defs.Vhosts[0]["name"] != "aiops" {
		t.Fatal("expected the single aiops vhost")
	}
	if len(defs.Users) != len(EventActors)+len(PoolActors) {
		t.Fatalf("users=%d want %d", len(defs.Users), len(EventActors)+len(PoolActors))
	}
	if len(defs.Queues) != 1+len(EventActors)+len(PoolActors) {
		t.Fatalf("queues=%d", len(defs.Queues))
	}
	if len(defs.Exchanges) != 1+len(EventActors) {
		t.Fatalf("exchanges=%d", len(defs.Exchanges))
	}
	if len(defs.Bindings) != 1+len(PoolActors)+len(BrokerLinks) {
		t.Fatalf("bindings=%d", len(defs.Bindings))
	}
	perms := map[string]rabbitPermission{}
	for _, p := range defs.Permissions {
		perms[p.User] = p
	}
	if p := perms["ops-worker"]; p.Read != "^task[.]ops$" || p.Write != "^$" || p.Configure != "^$" {
		t.Errorf("unexpected ops-worker ACL: %+v", p)
	}
	if p := perms["alert"]; p.Read != "^inbox[.]alert$" || p.Write != "^alert[.]v1$" {
		t.Errorf("unexpected alert ACL: %+v", p)
	}
	if p := perms["platform"]; p.Write != "^platform[.]v1$" || p.Read != "^inbox[.]platform$" {
		t.Errorf("unexpected platform ACL: %+v", p)
	}
	// Verify the salt+password SHA-256 format on one user against the secret file.
	for _, u := range defs.Users {
		if u.Name != "release-runner" {
			continue
		}
		password, _ := os.ReadFile(filepath.Join(root, "install", "amqp-release-runner"))
		salt, _ := os.ReadFile(filepath.Join(root, "rabbitmq", "release-runner.salt"))
		if u.PasswordHash != rabbitUserPasswordHash(salt, strings.TrimSpace(string(password))) {
			t.Error("password hash does not match salt+secret")
		}
		if u.HashingAlgorithm != "rabbit_password_hashing_sha256" {
			t.Error("unexpected hashing algorithm")
		}
	}
	// Quorum queue arguments must match shared.py.
	for _, q := range defs.Queues {
		if q.Name == "dead" {
			if len(q.Arguments) != 0 {
				t.Error("dead queue must have no arguments")
			}
			continue
		}
		if q.Arguments["x-queue-type"] != "quorum" || q.Arguments["x-dead-letter-exchange"] != "dead" ||
			q.Arguments["x-dead-letter-routing-key"] != q.Name || q.Arguments["x-delivery-limit"] != float64(8) {
			t.Errorf("queue %s has wrong arguments: %v", q.Name, q.Arguments)
		}
	}
}

func TestStoragePolicies(t *testing.T) {
	knowledge := storagePolicy("knowledge")
	raw, _ := json.Marshal(knowledge)
	if strings.Contains(string(raw), "s3:DeleteObject") {
		t.Error("knowledge policy must not allow delete")
	}
	bastion := storagePolicy("bastion")
	raw, _ = json.Marshal(bastion)
	if !strings.Contains(string(raw), "s3:DeleteObject") || !strings.Contains(string(raw), "aiops-bastion/casts/*") {
		t.Error("bastion policy must restrict DeleteObject to casts/*")
	}
}

func TestAdminPasswordRules(t *testing.T) {
	for _, bad := range []string{"short", " leading-space-12345", "trailing-12345 ", "line\nbreak-12345", strings.Repeat("x", 73)} {
		if validAdminPassword(bad) {
			t.Errorf("accepted invalid password %q", bad)
		}
	}
	for _, good := range []string{"Abcdefghij12", "correct-horse-battery-staple", "RFAPDz6U*!7gtvlsImvCdA"} {
		if !validAdminPassword(good) {
			t.Errorf("rejected valid password %q", good)
		}
	}
}

func TestGeneratedAdminPasswordWhenEnvMissing(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ADMIN_INITIAL_PASSWORD", "")
	t.Setenv("ADMIN_USERNAME", "")
	if err := runSecrets(root); err != nil {
		t.Fatalf("runSecrets: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "install", "admin-password"))
	if err != nil {
		t.Fatalf("admin password file: %v", err)
	}
	value := strings.TrimSpace(string(raw))
	if !validAdminPassword(value) || value == "RFAPDz6U*!7gtvlsImvCdA" {
		t.Fatalf("generated password must be strong and never the published demo password")
	}
}
