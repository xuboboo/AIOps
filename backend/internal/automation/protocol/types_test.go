package protocol

import (
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"testing"
)

func TestNoPartialInterpretation(t *testing.T) {
	v := Program{Engine: "go-ssh", Risk: "L1", Checks: []string{"uptime", "health"}}
	w := Work{Program: v, Digest: Digest(JSON(v)), Timeout: 15, Batch: 1, Targets: []p.SSHEndpoint{{Server: NewID(), Account: NewID(), Region: "lab"}}}
	if !w.Valid() {
		t.Fatal("valid test plan blocked")
	}
	w.Targets = append(w.Targets, w.Targets[0])
	if w.Valid() {
		t.Fatal("duplicate execution")
	}
	w.Targets = w.Targets[:1]
	for _, unsafe := range []string{"health\nmarker", "health; marker", "health | marker", "$UNRESOLVED", "../link", "*", "check.sh", "(marker)", "unknown", "health", "rm -r TEST_ONLY", "health && marker", "C:\\data\\*", "'health'"} {
		w.Program.Checks = []string{"health", unsafe}
		w.Digest = Digest(JSON(w.Program))
		if w.Valid() {
			t.Fatal("nonstandard request was accepted")
		}
	}
	w.Program = v
	w.Digest = Hash("other")
	if w.Valid() {
		t.Fatal("program changed after approval")
	}
	w.Program.Engine = "ansible"
	if w.Program.Supports() {
		t.Fatal("missing engine silently fell back")
	}
}
