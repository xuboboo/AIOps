package asset

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"testing"
)

// The attested identity is read from the server record, so the record must be
// specific enough for targetv1 to verify it later.
func TestAttestable(t *testing.T) {
	server := Record{Kind: "server", State: "active", Data: M{"address": "10.0.0.8", "port": float64(2222), "region": "lab"}}
	account := Record{Kind: "account", State: "active", Name: "reporter"}
	if port, reason := attestable(server, account); reason != "" || port != 2222 {
		t.Fatal(port, reason)
	}
	for label, change := range map[string]func(s *Record, a *Record){
		"not a server":      func(s *Record, a *Record) { s.Kind = "database" },
		"retired server":    func(s *Record, a *Record) { s.State = "retired" },
		"disabled account":  func(s *Record, a *Record) { a.State = "disabled" },
		"public address":    func(s *Record, a *Record) { s.Data["address"] = "203.0.113.9" },
		"hostname":          func(s *Record, a *Record) { s.Data["address"] = "lab-host" },
		"loopback":          func(s *Record, a *Record) { s.Data["address"] = "127.0.0.1" },
		"metadata address":  func(s *Record, a *Record) { s.Data["address"] = "169.254.169.254" },
		"missing address":   func(s *Record, a *Record) { delete(s.Data, "address") },
		"missing port":      func(s *Record, a *Record) { delete(s.Data, "port") },
		"port out of range": func(s *Record, a *Record) { s.Data["port"] = float64(70000) },
		"fractional port":   func(s *Record, a *Record) { s.Data["port"] = 22.5 },
		"port as text":      func(s *Record, a *Record) { s.Data["port"] = "22" },
		"missing region":    func(s *Record, a *Record) { delete(s.Data, "region") },
	} {
		s, a := server, account
		s.Data = M{}
		for k, v := range server.Data {
			s.Data[k] = v
		}
		change(&s, &a)
		if _, reason := attestable(s, a); reason == "" {
			t.Fatal(label, "accepted")
		}
	}
	if _, reason := attestable(server, Record{Kind: "account", State: "active", Name: "root"}); reason != "" {
		t.Fatal("root should be structurally attestable; module-specific checks apply")
	}
	if !attestNameAllowed("bastion", "root") || attestNameAllowed("automation", "root") || attestNameAllowed("delivery", "root") {
		t.Fatal("root must stay restricted to bastion")
	}
	if len(attestedPurposes) != 3 {
		t.Fatal(attestedPurposes)
	}
}
