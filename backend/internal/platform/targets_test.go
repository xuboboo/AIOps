package platform

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"math/big"
	"regexp"
	"strings"
	"testing"
	"time"
)

func bundle(t *testing.T) (string, string) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "lab"}, DNSNames: []string{"lab"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}))
}

// The stored list must satisfy every constraint connection_operations declares.
func TestTargetProfiles(t *testing.T) {
	path := regexp.MustCompile(`^/[a-zA-Z0-9._/-]+$`)
	name := regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)
	for id, p := range targetProfiles {
		if p.Label == "" || p.Port < 1 || p.Port > 65535 || !OneOf(p.Category, "storage", "model", "message", "observability", "other") || (p.Health != "" && p.Default != "") {
			t.Fatal(id)
		}
		for _, op := range p.Ops {
			if !OneOf(op.Verb, "GET", "POST") || !OneOf(op.ContentType, "application/json", "application/x-www-form-urlencoded", "application/x-protobuf") || !OneOf(op.Auth, "bearer", "basic", "signoz") || !name.MatchString(op.Name) || op.Module == "" {
				t.Fatal(id, op)
			}
			if !strings.HasPrefix(op.Path, "{") && !path.MatchString(op.Path) {
				t.Fatal(id, op.Path)
			}
		}
	}
	for _, provider := range []string{"probe", "message", "model"} {
		if _, ok := targetProfiles[provider]; !ok {
			t.Fatal("missing", provider)
		}
	}
	prom := targetProfiles["prometheus"].operations(targetSpec{})
	git := targetProfiles["git"].operations(targetSpec{})
	if len(prom) != 3 || prom[0].Path != "/api/v1/status/buildinfo" || prom[1].ContentType != "application/x-www-form-urlencoded" || prom[2].Token != "observability.monitor.write" || prom[0].Auth != "basic" {
		t.Fatal(prom)
	}
	if len(git) != 2 || git[0].Path != "/refs" || git[1].Path != "/source" || git[0].Module != "delivery" || git[0].Auth != "bearer" {
		t.Fatal(git)
	}
	probe := targetProfiles["probe"].operations(targetSpec{Health: "/healthz"})
	if len(probe) != 1 || probe[0].Name != "check" || probe[0].Path != "/healthz" || probe[0].Module != "observability" || probe[0].Verb != "GET" {
		t.Fatal(probe)
	}
	for v1, want := range map[bool]string{false: "/api/public/v2/metrics", true: "/api/public/metrics"} {
		ops := targetProfiles["langfuse"].operations(targetSpec{MetricsV1: v1})
		if len(ops) != 2 || ops[1].Path != want || ops[0].Auth != "basic" {
			t.Fatal(ops)
		}
	}
	// Fixed paths are never replaced by caller input.
	fixed := targetProfiles["signoz"].operations(targetSpec{Health: "/admin"})
	if fixed[0].Path != "/api/v1/health" || fixed[1].Path != "/api/v5/query_range" || fixed[1].Auth != "signoz" {
		t.Fatal(fixed)
	}
}

func TestTargetNormalize(t *testing.T) {
	cert, key := bundle(t)
	ca := func(v string) targetSpec {
		return targetSpec{Name: "生产监控", Provider: "prometheus", Host: "prom.example.com", Login: "observer", Credential: "unused", CA: v}
	}
	if _, reason := (targetSpec{Name: "x", Provider: "ssh"}).normalize(); reason == "" {
		t.Fatal("unknown provider accepted")
	}
	for _, host := range []string{"10.0.0.1", "127.0.0.1", "prom example.com", "-bad.example", "bad..example", "example.com:9090", "https://prom.example.com", "prom.example.com.", "::1"} {
		v := ca(cert)
		v.Host = host
		if _, reason := v.normalize(); reason == "" {
			t.Fatal("host accepted", host)
		}
	}
	for _, host := range []string{"prom-187de5ea-d", "aiops-inference", "prom.example.com", "a.b-c.example"} {
		v := ca(cert)
		v.Host = host
		if got, reason := v.normalize(); reason != "" || got.Host != host {
			t.Fatal(host, reason)
		}
	}
	in, reason := ca(cert).normalize()
	if reason != "" || in.Port != 443 || in.Health != "/-/ready" || in.Name != "生产监控" {
		t.Fatal(in, reason)
	}
	cases := map[string]func(v *targetSpec){
		"empty name":        func(v *targetSpec) { v.Name = " " },
		"long name":         func(v *targetSpec) { v.Name = strings.Repeat("长", 81) },
		"newline in name":   func(v *targetSpec) { v.Name = "a\nb" },
		"port zero range":   func(v *targetSpec) { v.Port = 65536 },
		"postgres login":    func(v *targetSpec) { v.Login = "postgres" },
		"login injected":    func(v *targetSpec) { v.Login = "observer:admin" },
		"no login":          func(v *targetSpec) { v.Login = "" },
		"private key":       func(v *targetSpec) { v.CA = cert + key },
		"only private key":  func(v *targetSpec) { v.CA = key },
		"not a bundle":      func(v *targetSpec) { v.CA = "-----BEGIN CERTIFICATE-----\nbroken\n-----END CERTIFICATE-----\n" },
		"empty bundle":      func(v *targetSpec) { v.CA = "" },
		"database on login": func(v *targetSpec) { v.Database = "metrics" },
	}
	for label, change := range cases {
		v := ca(cert)
		change(&v)
		in, reason := v.normalize()
		if reason == "" {
			t.Fatal(label, "accepted", in)
		}
	}
	// An irrelevant flag is dropped and a caller path gives way to the fixed one.
	if in, reason := ca(cert).normalize(); reason != "" || in.MetricsV1 || in.Health != "/-/ready" {
		t.Fatal(in, reason)
	}
	postgres := targetSpec{Name: "订单库", Provider: "postgres", Host: "db.internal", Login: "monitor_ro", Database: "orders", Credential: "k", CA: cert}
	if in, reason := postgres.normalize(); reason != "" || in.Port != 5432 || in.Health != "/" {
		t.Fatal(in, reason)
	}
	for label, change := range map[string]func(v *targetSpec){
		"superuser":    func(v *targetSpec) { v.Login = "postgres" },
		"no database":  func(v *targetSpec) { v.Database = "" },
		"bad database": func(v *targetSpec) { v.Database = "orders; drop" },
		"no login":     func(v *targetSpec) { v.Login = "" },
	} {
		v := postgres
		change(&v)
		if _, reason := v.normalize(); reason == "" {
			t.Fatal("postgres", label, "accepted")
		}
	}
	for _, provider := range []string{"signoz", "git", "probe", "message", "model"} {
		v := targetSpec{Name: "x", Provider: provider, Host: "service", Credential: "k", CA: cert, Health: "/ready"}
		in, reason := v.normalize()
		if reason != "" {
			t.Fatal(provider, reason)
		}
		switch provider {
		case "probe":
			if in.Health != "/ready" {
				t.Fatal(in.Health)
			}
		case "message", "model":
			if in.Health != "/ready" {
				t.Fatal(in.Health)
			}
		default:
			if in.Health == "/ready" {
				t.Fatal("fixed path replaced", provider)
			}
		}
		v.Login = "someone"
		if _, reason := v.normalize(); reason == "" {
			t.Fatal(provider, "login accepted")
		}
	}
	if len(targetProfiles["message"].operations(targetSpec{})) != 0 || len(targetProfiles["model"].operations(targetSpec{})) != 0 || len(targetProfiles["postgres"].operations(targetSpec{})) != 0 {
		t.Fatal("relays, models and databases carry no controlled operation")
	}
	for _, health := range []string{"", "health", "/a/../admin", "//double", "/a?x=1", "/a b", "/" + strings.Repeat("a", 201)} {
		v := targetSpec{Name: "x", Provider: "probe", Host: "service", Credential: "k", CA: cert, Health: health}
		if _, reason := v.normalize(); reason == "" {
			t.Fatal("probe path accepted", health)
		}
	}
	defaults := targetSpec{Name: "x", Provider: "model", Host: "llm", Credential: "k", CA: cert}
	if in, reason := defaults.normalize(); reason != "" || in.Health != "/v1/models" || in.Port != 443 {
		t.Fatal(in.Health, reason)
	}
	if _, reason := (targetSpec{Name: "x", Provider: "probe", Host: "service", Credential: "k", CA: cert, MetricsV1: true}).normalize(); reason == "" {
		t.Fatal("probe without path accepted")
	}
}

func TestDnsHostAndPaths(t *testing.T) {
	for host, want := range map[string]bool{"prom.example.com": true, "repo-1a2b3c4d": true, "A.Example": true, "10.0.0.1": false, "fd00::1": false, "a..b": false, "a-": false, "-a": false, "": false, strings.Repeat("a.", 200) + "com": false} {
		if dnsHost(host) != want {
			t.Fatal(host, want)
		}
	}
	for path, want := range map[string]bool{"/healthz": true, "/api/v1/models": true, "/-/ready": true, "/a/../admin": false, "//x": false, "health": false, "/a?b=1": false, "/a#b": false, "/a%20b": false, "/": false} {
		if probePath(path) != want {
			t.Fatal(path, want)
		}
	}
	cert, key := bundle(t)
	if publicBundle(cert+cert) != true || publicBundle(key) != false || publicBundle(cert+"\n"+key) != false || publicBundle("") != false || publicBundle(strings.Repeat("a", 131073)) != false {
		t.Fatal("bundle rules")
	}
}
