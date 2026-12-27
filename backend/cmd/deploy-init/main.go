// Command deploy-init implements the one-shot jobs of the production compose
// stack. It reuses the deployment-owned catalogs and SQL migrations embedded
// through package deployassets; it never invents sample data or demo accounts.
package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	deployassets "github.com/xuboboo/AIOps"
)

// ProductVersion is written into the release metadata and used by the compose
// image tag. It is matched against deploy/bom.lock.json by scripts/bom.py.
const ProductVersion = "1.1.0"

// BusinessModules lists the nine installable modules; the manifests under
// backend/internal/*/module.json are the authority for everything else.
var BusinessModules = []string{"asset", "observability", "automation", "delivery", "alert", "aiops", "knowledge", "itsm", "bastion"}

// StoreModules mirror scripts/shared.py STORE: only these receive storage secrets.
var StoreModules = []string{"knowledge", "itsm", "delivery", "bastion"}

// EventActors mirror scripts/shared.py EVENTS and POOLS.
var EventActors = []string{"asset", "alert", "itsm", "automation", "delivery", "platform"}
var PoolActors = []string{"ops-worker", "build-runner", "release-runner"}

var PoolByWorker = map[string]string{
	"ops-worker": "ops", "build-runner": "build", "release-runner": "release", "session-gateway": "session",
}

// RunnerPolicy mirrors scripts/runners.py POLICY: pool -> worker, owning module,
// and the exact dispatch routes the deployment-owned dispatch_routes table gets.
// Target values are (capability, target permission).
type runnerPolicy struct {
	Worker string
	Pool   string
	Module string
	Routes [][2]string
}

var RunnerPolicies = []runnerPolicy{
	{"session-gateway", "session", "bastion", nil},
	{"ops-worker", "ops", "automation", [][2]string{{"ssh-inspection", "automation.server.execute"}}},
	{"build-runner", "build", "delivery", [][2]string{{"native-package", "delivery.project.build"}, {"container-package", "delivery.project.build"}}},
	{"release-runner", "release", "delivery", [][2]string{{"release-package", "delivery.server.release"}}},
}

// RetiredStore mirrors scripts/shared.py RETIRED_STORE: storage identities that
// older deployments may still contain and the escrow cleanup must remove.
var RetiredStore = []string{"automation", "session-gateway", "build-runner", "release-runner", "ops-worker"}

// BrokerLinks mirrors scripts/shared.py LINKS: (source exchange, destination inbox, routing key).
var BrokerLinks = [][3]string{
	{"alert", "itsm", "alert.incident.*.v1"},
	{"automation", "alert", "automation.failure.escalated.v1"},
	{"delivery", "alert", "delivery.failure.escalated.v1"},
	{"delivery", "alert", "delivery.ota.*.v1"},
	{"alert", "automation", "alert.remediation.*.v1"},
}

var moduleIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func main() {
	command := ""
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	root := os.Getenv("AIOPS_INIT_SECRETS_DIR")
	if root == "" {
		if command == "minio-health" {
			root = "/run/secrets"
		} else {
			root = "/secrets"
		}
	}
	var err error
	switch command {
	case "secrets":
		err = runSecrets(root)
	case "database":
		err = runDatabase(root)
	case "minio":
		err = runMinIO(root)
	case "minio-health":
		err = runMinIOHealth(root)
	default:
		fmt.Fprintln(os.Stderr, "usage: deploy-init secrets|database|minio|minio-health")
		os.Exit(2)
	}
	if err != nil {
		// Only our own sanitized errors reach this line; secrets are never included.
		fmt.Fprintf(os.Stderr, "deploy-init %s failed: %v\n", command, err)
		os.Exit(1)
	}
}

// ---------------------------------------------------------------- assets ----

type moduleManifest struct {
	ID              string            `json:"id"`
	Label           string            `json:"label"`
	Service         string            `json:"service"`
	Port            int               `json:"port"`
	Installed       bool              `json:"installed"`
	ContractVersion string            `json:"contractVersion"`
	Version         string            `json:"version"`
	Requires        []string          `json:"requires"`
	Health          map[string]string `json:"health"`
}

type catalogModule struct {
	ID  string
	Raw []byte
}

var versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// loadCatalog reads the embedded manifests and applies the deployment-trust
// checks that scripts/catalog.py applies before any SQL transaction.
func loadCatalog() ([]catalogModule, error) {
	trustRaw, err := deployassets.Files.ReadFile("deploy/trusted-services.json")
	if err != nil {
		return nil, fmt.Errorf("read trusted services: %w", err)
	}
	var trust map[string]int
	if err := json.Unmarshal(trustRaw, &trust); err != nil {
		return nil, fmt.Errorf("parse trusted services: %w", err)
	}
	paths, err := fs.Glob(deployassets.Files, "backend/internal/*/module.json")
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	var out []catalogModule
	seen := map[string]bool{}
	for _, manifestPath := range paths {
		raw, err := deployassets.Files.ReadFile(manifestPath)
		if err != nil {
			return nil, err
		}
		var m moduleManifest
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("parse %s: %w", manifestPath, err)
		}
		dir := strings.Split(strings.TrimPrefix(manifestPath, "backend/internal/"), "/")[0]
		if m.ID != dir || m.Service != m.ID || !moduleIDPattern.MatchString(m.ID) {
			return nil, fmt.Errorf("manifest %s does not match its trusted service", manifestPath)
		}
		port, trusted := trust[m.ID]
		if !trusted || port != m.Port || m.Port != 8080 {
			return nil, fmt.Errorf("manifest %s is not in the trusted service table", manifestPath)
		}
		if !m.Installed || m.ContractVersion != "v1" || !versionPattern.MatchString(m.Version) ||
			m.Label == "" || m.Health["live"] != "/healthz" || m.Health["ready"] != "/readyz" {
			return nil, fmt.Errorf("manifest %s has invalid deployment fields", manifestPath)
		}
		if seen[m.ID] {
			return nil, fmt.Errorf("duplicate manifest %s", manifestPath)
		}
		seen[m.ID] = true
		for _, dep := range m.Requires {
			if dep == m.ID || trust[dep] == 0 {
				return nil, fmt.Errorf("manifest %s has an unknown dependency", manifestPath)
			}
		}
		out = append(out, catalogModule{ID: m.ID, Raw: raw})
	}
	if len(out) != len(BusinessModules) || len(seen) != len(BusinessModules) {
		return nil, fmt.Errorf("expected %d business manifests, found %d", len(BusinessModules), len(out))
	}
	for _, name := range BusinessModules {
		if !seen[name] {
			return nil, fmt.Errorf("missing business manifest %s", name)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// catalogJSON returns the exact JSON value published into module_catalog.
// Keys are ordered like Python's json.dumps(sort_keys=True) and HTML escaping
// is disabled so labels remain literal UTF-8.
func catalogJSON(modules []catalogModule) ([]byte, error) {
	var values []any
	for _, m := range modules {
		var v any
		if err := json.Unmarshal(m.Raw, &v); err != nil {
			return nil, err
		}
		values = append(values, v)
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(values); err != nil {
		return nil, err
	}
	return []byte(strings.TrimSpace(b.String())), nil
}

// migrationFile returns one embedded migration with the label/checksum used by
// the existing scripts/d0.py migration bookkeeping.
type migrationFile struct {
	Label string
	SQL   string
	Sum   string
}

func migrationsFor(module string) ([]migrationFile, error) {
	if !moduleIDPattern.MatchString(module) {
		return nil, fmt.Errorf("invalid module name %q", module)
	}
	var out []migrationFile
	for _, base := range []string{"pkg/web", "internal/" + module} {
		paths, err := fs.Glob(deployassets.Files, "backend/"+base+"/migrations/*.sql")
		if err != nil {
			return nil, err
		}
		sort.Strings(paths)
		for _, p := range paths {
			raw, err := deployassets.Files.ReadFile(p)
			if err != nil {
				return nil, err
			}
			sum := sha256.Sum256(raw)
			out = append(out, migrationFile{
				Label: strings.TrimPrefix(p, "backend/"),
				SQL:   string(raw),
				Sum:   hex.EncodeToString(sum[:]),
			})
		}
	}
	return out, nil
}

// ------------------------------------------------------------- file helpers --

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// readOrCreate returns an existing file unchanged. On absence it calls make and
// writes the result atomically enough for a single-host bootstrap (0600 first,
// tightened by harden). This mirrors bootstrap.private(): existing secrets are
// reused, never silently rotated.
func readOrCreate(p string, make func() ([]byte, error)) ([]byte, error) {
	if data, err := os.ReadFile(p); err == nil {
		return data, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	data, err := make()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		return nil, err
	}
	return data, nil
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return nil, err
	}
	return b, nil
}

// tokenSecret mirrors secrets.token_urlsafe(32): 32 random bytes, URL-safe, no padding.
func tokenSecret() ([]byte, error) {
	b, err := randomBytes(32)
	if err != nil {
		return nil, err
	}
	return []byte(base64.RawURLEncoding.EncodeToString(b)), nil
}

func secretFile(p string) (string, error) {
	data, err := readOrCreate(p, tokenSecret)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// writeGenerated writes content derived from existing secrets, but leaves an
// identical file untouched. That matters on re-runs: hardenSecrets makes
// secret files read-only, and Docker Desktop bind mounts surface a read-only
// host attribute as a permission error if the initializer blindly rewrites.
func writeGenerated(p string, data []byte, mode fs.FileMode) error {
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	// A changed generated file may have been hardened by a previous run;
	// make its parent and itself writable again before replacing it.
	_ = os.Chmod(filepath.Dir(p), 0o700)
	if _, err := os.Stat(p); err == nil {
		_ = os.Chmod(p, 0o600)
	}
	return os.WriteFile(p, data, mode)
}

func uuidFile(p string) (string, error) {
	data, err := readOrCreate(p, func() ([]byte, error) { return []byte(uuid.NewString()), nil })
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// ---------------------------------------------------------------- PKI ------

func loadOrCreateKey(p string) (*ecdsa.PrivateKey, error) {
	if raw, err := os.ReadFile(p); err == nil {
		block, _ := pem.Decode(raw)
		if block == nil {
			return nil, fmt.Errorf("key %s is not PEM", filepath.Base(p))
		}
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse key %s: %w", filepath.Base(p), err)
		}
		key, ok := parsed.(*ecdsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("key %s is not ECDSA", filepath.Base(p))
		}
		return key, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(p, pemBytes, 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func parseCertFile(p string) (*x509.Certificate, error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, fmt.Errorf("%s is not a PEM certificate", filepath.Base(p))
	}
	return x509.ParseCertificate(block.Bytes)
}

// generatePKI builds the same single-host CA and per-actor certificates as
// scripts/bootstrap.py. The identity protocol (SPIFFE URI + mutual TLS) is not
// changed: only server certificates for public/postgres/minio/rabbitmq omit the
// client-auth SPIFFE identity, exactly like the existing bootstrap.
func generatePKI(root string) (map[string]*x509.Certificate, error) {
	caKey, err := loadOrCreateKey(filepath.Join(root, "ca", "tls.key"))
	if err != nil {
		return nil, err
	}
	caPath := filepath.Join(root, "ca", "tls.crt")
	var caCert *x509.Certificate
	if raw, err := os.ReadFile(caPath); err == nil {
		block, _ := pem.Decode(raw)
		if block == nil {
			return nil, errors.New("CA certificate is not PEM")
		}
		caCert, err = x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse CA certificate: %w", err)
		}
	} else if errors.Is(err, fs.ErrNotExist) {
		now := time.Now().UTC()
		serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		if err != nil {
			return nil, err
		}
		serial.Add(serial, big.NewInt(1))
		name := pkix.Name{CommonName: "AIOps D0 ca"}
		tmpl := &x509.Certificate{
			Subject: name, Issuer: name, SerialNumber: serial,
			NotBefore: now.Add(-10 * time.Minute), NotAfter: now.Add(180 * 24 * time.Hour),
			BasicConstraintsValid: true, IsCA: true,
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &caKey.PublicKey, caKey)
		if err != nil {
			return nil, err
		}
		caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
		if err := os.WriteFile(caPath, caPEM, 0o600); err != nil {
			return nil, err
		}
		caCert, err = x509.ParseCertificate(der)
		if err != nil {
			return nil, err
		}
	} else {
		return nil, err
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caCert.Raw})

	names := append([]string{}, BusinessModules...)
	names = append(names, "platform", "gateway", "postgres", "public", "minio", "rabbitmq")
	for _, p := range RunnerPolicies {
		names = append(names, p.Worker)
	}
	unique := map[string]bool{}
	for _, name := range names {
		unique[name] = true
	}
	ordered := make([]string, 0, len(unique))
	for name := range unique {
		ordered = append(ordered, name)
	}
	sort.Strings(ordered)

	certs := map[string]*x509.Certificate{}
	for _, name := range ordered {
		folder := filepath.Join(root, name)
		certPath := filepath.Join(folder, "tls.crt")
		key, err := loadOrCreateKey(filepath.Join(folder, "tls.key"))
		if err != nil {
			return nil, err
		}
		if raw, err := os.ReadFile(certPath); err == nil {
			block, _ := pem.Decode(raw)
			if block == nil {
				return nil, fmt.Errorf("certificate for %s is not PEM", name)
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, fmt.Errorf("parse certificate for %s: %w", name, err)
			}
			certs[name] = cert
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		} else {
			now := time.Now().UTC()
			serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
			if err != nil {
				return nil, err
			}
			serial.Add(serial, big.NewInt(1))
			subject := pkix.Name{CommonName: "AIOps D0 " + name}
			tmpl := &x509.Certificate{
				Subject: subject, Issuer: caCert.Subject, SerialNumber: serial,
				NotBefore: now.Add(-10 * time.Minute), NotAfter: now.Add(365 * 24 * time.Hour),
				BasicConstraintsValid: true, IsCA: false,
				DNSNames:    []string{name, "localhost"},
				IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
			}
			exempt := name == "public" || name == "postgres" || name == "minio" || name == "rabbitmq"
			if exempt {
				tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
			} else {
				uri, err := url.Parse("spiffe://aiops.local/module/" + name)
				if err != nil {
					return nil, err
				}
				tmpl.URIs = []*url.URL{uri}
				tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}
			}
			der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
			if err != nil {
				return nil, err
			}
			if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(folder, "ca.crt"), caPEM, 0o600); err != nil {
				return nil, err
			}
			certs[name], err = x509.ParseCertificate(der)
			if err != nil {
				return nil, err
			}
		}
	}
	return certs, nil
}

// ------------------------------------------------------------ secrets job ----

func adminUsername() (string, error) {
	value := strings.ToLower(strings.TrimSpace(os.Getenv("ADMIN_USERNAME")))
	if value == "" {
		value = "admin"
	}
	if !regexp.MustCompile(`^[a-z][a-z0-9_.-]{1,47}$`).MatchString(value) {
		return "", errors.New("ADMIN_USERNAME must be a lowercase login name of 2-48 characters")
	}
	return value, nil
}

func validAdminPassword(value string) bool {
	if value == "" || value != strings.TrimSpace(value) || strings.ContainsAny(value, "\r\n") {
		return false
	}
	runes := utf8.RuneCountInString(value)
	return runes >= 12 && runes <= 72 && len([]byte(value)) <= 72
}

// initialAdminPassword reproduces the D-05 bootstrap rule: an existing file is
// authoritative; otherwise ADMIN_INITIAL_PASSWORD is used when provided; a
// missing env value yields a random high-entropy password. The value is only
// written to install/admin-password and is never printed.
func initialAdminPassword(root string) (string, error) {
	p := filepath.Join(root, "install", "admin-password")
	if raw, err := os.ReadFile(p); err == nil {
		value := strings.TrimSpace(string(raw))
		if value == "" {
			return "", errors.New("install/admin-password is empty")
		}
		return value, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	value := os.Getenv("ADMIN_INITIAL_PASSWORD")
	if value == "" {
		b, err := randomBytes(24)
		if err != nil {
			return "", err
		}
		value = base64.RawURLEncoding.EncodeToString(b) + "!Aa"
	}
	if !validAdminPassword(value) {
		return "", errors.New("ADMIN_INITIAL_PASSWORD must be 12-72 characters, at most 72 UTF-8 bytes, without surrounding whitespace")
	}
	if _, err := readOrCreate(p, func() ([]byte, error) { return []byte(value), nil }); err != nil {
		return "", err
	}
	return value, nil
}

func dsnFor(module, password string) string {
	// Mirrors bootstrap.Bootstrap: only the runtime secret is embedded; host,
	// database and TLS verification root are fixed for the compose network.
	return "postgres://" + module + "_app:" + password + "@postgres:5432/postgres?sslmode=verify-full&sslrootcert=/run/secrets/ca.crt&connect_timeout=4"
}

func brokerUsers() []string {
	out := append([]string{}, EventActors...)
	out = append(out, PoolActors...)
	return out
}

// rabbitUserPasswordHash reproduces shared.py's RabbitMQ SHA-256 hashing:
// base64(salt + sha256(salt + password)).
func rabbitUserPasswordHash(salt []byte, password string) string {
	h := sha256.New()
	h.Write(salt)
	h.Write([]byte(password))
	return base64.StdEncoding.EncodeToString(append(append([]byte{}, salt...), h.Sum(nil)...))
}

type rabbitUser struct {
	Name             string   `json:"name"`
	PasswordHash     string   `json:"password_hash"`
	HashingAlgorithm string   `json:"hashing_algorithm"`
	Tags             []string `json:"tags"`
}
type rabbitPermission struct {
	User      string `json:"user"`
	Vhost     string `json:"vhost"`
	Configure string `json:"configure"`
	Write     string `json:"write"`
	Read      string `json:"read"`
}
type rabbitQueue struct {
	Name       string         `json:"name"`
	Vhost      string         `json:"vhost"`
	Durable    bool           `json:"durable"`
	AutoDelete bool           `json:"auto_delete"`
	Arguments  map[string]any `json:"arguments"`
}
type rabbitExchange struct {
	Name       string         `json:"name"`
	Type       string         `json:"type"`
	Vhost      string         `json:"vhost"`
	Durable    bool           `json:"durable"`
	AutoDelete bool           `json:"auto_delete"`
	Internal   bool           `json:"internal"`
	Arguments  map[string]any `json:"arguments"`
}
type rabbitBinding struct {
	Source          string         `json:"source"`
	Vhost           string         `json:"vhost"`
	Destination     string         `json:"destination"`
	DestinationType string         `json:"destination_type"`
	RoutingKey      string         `json:"routing_key"`
	Arguments       map[string]any `json:"arguments"`
}
type rabbitDefinitions struct {
	Vhosts      []map[string]any   `json:"vhosts"`
	Users       []rabbitUser       `json:"users"`
	Permissions []rabbitPermission `json:"permissions"`
	Queues      []rabbitQueue      `json:"queues"`
	Exchanges   []rabbitExchange   `json:"exchanges"`
	Bindings    []rabbitBinding    `json:"bindings"`
}

const rabbitConfig = `listeners.tcp = none
listeners.ssl.default = 5671
ssl_options.cacertfile = /run/secrets/ca.crt
ssl_options.certfile = /run/secrets/tls.crt
ssl_options.keyfile = /run/secrets/tls.key
ssl_options.verify = verify_none
ssl_options.fail_if_no_peer_cert = false
definitions.import_backend = local_filesystem
definitions.local.path = /run/secrets/definitions.json
loopback_users.guest = true
vm_memory_high_watermark.absolute = 260MiB
disk_free_limit.absolute = 256MB
log.console.level = warning
`

// alertmanagerDefaultConfig is the bootstrap policy used only until T05 writes
// its first UI-managed configuration. It drops alerts (aiops_null receiver) so
// a half-configured instance never forwards to an unauthenticated destination.
// T05 replaces this file and calls POST /-/reload on its first reconciliation.
const alertmanagerDefaultConfig = `global:
  resolve_timeout: 5m
route:
  receiver: aiops_null
  group_by: ["alertname", "aiops_environment", "aiops_target_id"]
  group_wait: 30s
  group_interval: 5m
  repeat_interval: 4h
receivers:
  - name: aiops_null
`

// buildRabbitDefinitions builds the deployment-owned vhost, users, ACLs,
// exchanges, quorum queues and bindings used by the existing scripts/shared.py.
func buildRabbitDefinitions(root string) (*rabbitDefinitions, error) {
	defs := &rabbitDefinitions{
		Vhosts:      []map[string]any{{"name": "aiops"}},
		Users:       []rabbitUser{},
		Permissions: []rabbitPermission{},
		Queues:      []rabbitQueue{},
		Exchanges:   []rabbitExchange{},
		Bindings:    []rabbitBinding{},
	}
	addExchange := func(name string) {
		defs.Exchanges = append(defs.Exchanges, rabbitExchange{Name: name, Type: "topic", Vhost: "aiops", Durable: true, Arguments: map[string]any{}})
	}
	addQueue := func(name string) {
		args := map[string]any{}
		if name != "dead" {
			args = map[string]any{
				"x-queue-type": "quorum", "x-delivery-limit": 8,
				"x-dead-letter-exchange": "dead", "x-dead-letter-routing-key": name,
			}
		}
		defs.Queues = append(defs.Queues, rabbitQueue{Name: name, Vhost: "aiops", Durable: true, Arguments: args})
	}
	addBinding := func(source, destination, key string) {
		defs.Bindings = append(defs.Bindings, rabbitBinding{Source: source, Vhost: "aiops", Destination: destination, DestinationType: "queue", RoutingKey: key, Arguments: map[string]any{}})
	}
	addExchange("dead")
	addQueue("dead")
	addBinding("dead", "dead", "#")

	for _, name := range brokerUsers() {
		password, err := secretFile(filepath.Join(root, "install", "amqp-"+name))
		if err != nil || password == "" {
			return nil, fmt.Errorf("missing AMQP secret for %s", name)
		}
		saltPath := filepath.Join(root, "rabbitmq", name+".salt")
		salt, err := readOrCreate(saltPath, func() ([]byte, error) { return randomBytes(4) })
		if err != nil {
			return nil, err
		}
		if len(salt) != 4 {
			return nil, fmt.Errorf("invalid salt for %s", name)
		}
		defs.Users = append(defs.Users, rabbitUser{
			Name: name, PasswordHash: rabbitUserPasswordHash(salt, password),
			HashingAlgorithm: "rabbit_password_hashing_sha256", Tags: []string{},
		})
		write, read := "^$", "^inbox[.]"+name+"$"
		if pool, isPool := PoolByWorker[name]; isPool {
			read = "^task[.]" + pool + "$"
			addQueue("task." + pool)
			addBinding("platform.v1", "task."+pool, pool)
		} else {
			addQueue("inbox." + name)
			addExchange(name + ".v1")
			write = "^" + name + "[.]v1$"
		}
		defs.Permissions = append(defs.Permissions, rabbitPermission{User: name, Vhost: "aiops", Configure: "^$", Write: write, Read: read})
	}
	for _, link := range BrokerLinks {
		addBinding(link[0]+".v1", "inbox."+link[1], link[2])
	}
	return defs, nil
}

func runSecrets(root string) error {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	if _, err := adminUsername(); err != nil {
		return err
	}
	if _, err := generatePKI(root); err != nil {
		return fmt.Errorf("certificates: %w", err)
	}

	vault, err := readOrCreate(filepath.Join(root, "platform", "vault_key"), func() ([]byte, error) { return randomBytes(32) })
	if err != nil {
		return fmt.Errorf("vault key: %w", err)
	}
	if len(vault) != 32 {
		return errors.New("platform/vault_key must be 32 bytes")
	}
	if _, err := secretFile(filepath.Join(root, "postgres", "password")); err != nil {
		return fmt.Errorf("postgres secret: %w", err)
	}
	if _, err := uuidFile(filepath.Join(root, "install", "group")); err != nil {
		return err
	}
	if _, err := uuidFile(filepath.Join(root, "install", "user")); err != nil {
		return err
	}

	dbActors := append([]string{"platform"}, BusinessModules...)
	for _, name := range dbActors {
		pwd, err := secretFile(filepath.Join(root, "install", name+".db"))
		if err != nil {
			return fmt.Errorf("database secret for %s: %w", name, err)
		}
		if pwd == "" {
			return fmt.Errorf("database secret for %s is empty", name)
		}
		// d0.py calls secret() for the migration role during migrate(); keep
		// the same files so both deployment paths can share a secrets directory.
		if _, err := secretFile(filepath.Join(root, "install", name+".migration")); err != nil {
			return fmt.Errorf("migration secret for %s: %w", name, err)
		}
		if _, err := readOrCreate(filepath.Join(root, name, "db_runtime"), func() ([]byte, error) {
			return []byte(dsnFor(name, pwd)), nil
		}); err != nil {
			return fmt.Errorf("runtime DSN for %s: %w", name, err)
		}
	}

	// The gateway serves the public TLS certificate in optional HTTPS mode and
	// keeps its mTLS identity certificate for internal calls. bootstrap.py makes
	// both available in the gateway secret directory.
	for ext, src := range map[string]string{"crt": "public/tls.crt", "key": "public/tls.key"} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(src)))
		if err != nil {
			return err
		}
		if err := writeGenerated(filepath.Join(root, "gateway", "public."+ext), raw, 0o600); err != nil {
			return err
		}
	}
	if _, err := initialAdminPassword(root); err != nil {
		return err
	}

	// MinIO server root credentials and TLS material expected by its certs-dir.
	rootUser, err := readOrCreate(filepath.Join(root, "minio", "root-user"), func() ([]byte, error) {
		b, err := randomBytes(6)
		if err != nil {
			return nil, err
		}
		return []byte("root-" + hex.EncodeToString(b)), nil
	})
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(rootUser))) < 8 {
		return errors.New("minio root user is empty")
	}
	if _, err := secretFile(filepath.Join(root, "minio", "root-password")); err != nil {
		return err
	}
	for dst, src := range map[string]string{"private.key": "minio/tls.key", "public.crt": "minio/tls.crt"} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(src)))
		if err != nil {
			return err
		}
		if err := writeGenerated(filepath.Join(root, "minio", dst), raw, 0o600); err != nil {
			return err
		}
	}

	for _, name := range StoreModules {
		if _, err := secretFile(filepath.Join(root, "install", "storage-"+name)); err != nil {
			return fmt.Errorf("storage secret for %s: %w", name, err)
		}
	}
	for _, name := range brokerUsers() {
		if _, err := secretFile(filepath.Join(root, "install", "amqp-"+name)); err != nil {
			return fmt.Errorf("AMQP secret for %s: %w", name, err)
		}
	}

	defs, err := buildRabbitDefinitions(root)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(defs)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(root, "rabbitmq"), 0o700); err != nil {
		return err
	}
	if err := writeGenerated(filepath.Join(root, "rabbitmq", "rabbitmq.conf"), []byte(rabbitConfig), 0o600); err != nil {
		return err
	}
	if err := writeGenerated(filepath.Join(root, "rabbitmq", "definitions.json"), encoded, 0o600); err != nil {
		return err
	}

	// Managed Alertmanager configuration and its internal webhook bearer token.
	// T05 owns the generated policy after bootstrap; existing files are never
	// overwritten on a re-run (that would undo UI-managed routes/silences).
	if _, err := secretFile(filepath.Join(root, "alertmanager", "webhook-token")); err != nil {
		return fmt.Errorf("alertmanager webhook token: %w", err)
	}
	for _, sub := range []string{"config", "data"} {
		if err := os.MkdirAll(filepath.Join(root, "alertmanager", sub), 0o700); err != nil {
			return fmt.Errorf("alertmanager %s directory: %w", sub, err)
		}
	}
	if _, err := readOrCreate(filepath.Join(root, "alertmanager", "config", "alertmanager.yml"), func() ([]byte, error) {
		return []byte(alertmanagerDefaultConfig), nil
	}); err != nil {
		return fmt.Errorf("alertmanager bootstrap config: %w", err)
	}

	if err := hardenSecrets(root); err != nil {
		return fmt.Errorf("harden secrets: %w", err)
	}
	fmt.Printf("deploy-init: secrets ready in %s (certificates=%d, rabbitmq users=%d, minio buckets=%d)\n",
		root, len(BusinessModules)+len(RunnerPolicies)+5, len(defs.Users), len(StoreModules))
	return nil
}

// hardenSecrets makes the bind-mounted secret directories usable by their
// unprivileged container users while keeping each service's directory its own.
// The host tree is still protected by the restrictive root .local directory.
func hardenSecrets(root string) error {
	if runtime.GOOS == "windows" {
		// Docker Desktop bind mounts do not use host POSIX ownership; the
		// production runtime is Linux. Unit tests on Windows keep files writable.
		return nil
	}
	const appUID = 65532
	const appGID = 65532
	appDirs := append([]string{"gateway", "platform"}, BusinessModules...)
	for _, p := range RunnerPolicies {
		appDirs = append(appDirs, p.Worker)
	}

	walkModes := func(dir string, dirMode, fileMode fs.FileMode, uid, gid int) error {
		return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			mode := fileMode
			if d.IsDir() {
				mode = dirMode
			}
			if err := os.Chmod(p, mode); err != nil {
				return err
			}
			if uid >= 0 {
				if err := os.Chown(p, uid, gid); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err := os.Chmod(root, 0o700); err != nil {
		return err
	}
	for _, name := range appDirs {
		if err := walkModes(filepath.Join(root, name), 0o700, 0o400, appUID, appGID); err != nil {
			return err
		}
	}
	// MinIO and its health probe run as 65532 in the self-built image.
	if err := walkModes(filepath.Join(root, "minio"), 0o700, 0o400, appUID, appGID); err != nil {
		return err
	}
	// PostgreSQL runs its entrypoint as root; certs must be readable by the
	// postgres server user, the private key is copied inside the container.
	pgDir := filepath.Join(root, "postgres")
	if err := walkModes(pgDir, 0o755, 0o444, -1, -1); err != nil {
		return err
	}
	for _, name := range []string{"password", "tls.key"} {
		if err := os.Chmod(filepath.Join(pgDir, name), 0o400); err != nil {
			return err
		}
	}
	// RabbitMQ runs as its own image user; only its own directory is mounted.
	if err := walkModes(filepath.Join(root, "rabbitmq"), 0o755, 0o444, -1, -1); err != nil {
		return err
	}
	for _, name := range []string{"install", "ca", "public"} {
		if err := walkModes(filepath.Join(root, name), 0o700, 0o400, -1, -1); err != nil {
			return err
		}
	}
	// Both the T05 alert process and the managed Alertmanager run as 65532.
	// T05 must be able to replace config/alertmanager.yml and Alertmanager must
	// read it plus write its storage directory, so these stay owner-writable.
	if err := walkModes(filepath.Join(root, "alertmanager"), 0o700, 0o600, appUID, appGID); err != nil {
		return err
	}
	return nil
}

// ------------------------------------------------------------- minio health --

func runMinIOHealth(root string) error {
	caPEM, err := os.ReadFile(filepath.Join(root, "ca.crt"))
	if err != nil {
		return fmt.Errorf("read CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return errors.New("invalid CA certificate")
	}
	client := &http.Client{
		Timeout:   4 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, DisableKeepAlives: true},
	}
	res, err := client.Get("https://localhost:9000/minio/health/ready")
	if err != nil {
		return errors.New("minio readiness endpoint unreachable")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("minio not ready (status %d)", res.StatusCode)
	}
	return nil
}

// helper used by tests and init code to compare against embedded file lists.
func embeddedAssetPaths() []string {
	var out []string
	_ = fs.WalkDir(deployassets.Files, "backend", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && (strings.HasSuffix(p, ".sql") || strings.HasSuffix(p, "module.json")) {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out
}
