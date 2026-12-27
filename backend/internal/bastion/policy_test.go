package bastion

import (
	"testing"
	"time"
)

func validPolicy(mode string) Policy {
	now := time.Now()
	return Policy{
		Server: "s", Account: "a", Mode: mode,
		Starts: now.Add(-time.Minute), Ends: now.Add(24 * time.Hour),
		Duration: 900, Idle: 120, Operations: []string{"connect", "command"},
		Recording: true, Days: 7,
	}
}

func TestPolicySSHValidation(t *testing.T) {
	v := validPolicy("ssh")
	if !v.valid() {
		t.Fatal("valid ssh policy rejected")
	}
	v.Recording = false
	if v.valid() {
		t.Fatal("ssh policy without recording accepted")
	}
	v = validPolicy("ssh")
	v.Operations = []string{"connect", "list", "upload", "download"}
	if v.valid() {
		t.Fatal("interactive ssh policy without command accepted")
	}
	v.Operations = append(v.Operations, "command")
	if !v.valid() {
		t.Fatal("ssh policy with file operations rejected")
	}
	v.Duration = 7200
	if !v.valid() {
		t.Fatal("longer interactive session rejected")
	}
	v = validPolicy("ssh")
	v.FileRoot = "../outside"
	if v.valid() {
		t.Fatal("relative file root accepted")
	}
	v.FileRoot = "/srv/data/"
	if v.valid() {
		t.Fatal("unclean file root accepted")
	}
}

func TestPolicyDenyCommands(t *testing.T) {
	v := validPolicy("ssh")
	v.DenyCommands = []string{`(?i)\brm\s+-rf\s+/`, `\bmkfs\b`}
	if !v.valid() {
		t.Fatal("valid deny patterns rejected")
	}
	if allow, reason := v.commandAllowed("rm -rf /tmp/x"); allow || reason == "" {
		t.Fatal("deny pattern did not block command")
	}
	if allow, _ := v.commandAllowed("ls -al /tmp"); !allow {
		t.Fatal("ordinary command blocked")
	}
	v.DenyCommands = []string{"("}
	if v.valid() {
		t.Fatal("invalid regexp accepted")
	}
}

func TestPolicyLegacyLimits(t *testing.T) {
	v := validPolicy("readonly")
	v.Duration = 7200
	if v.valid() {
		t.Fatal("legacy mode accepted a longer than one-hour session")
	}
	v = validPolicy("files")
	v.Operations = []string{"connect", "command"}
	if v.valid() {
		t.Fatal("legacy mode accepted ssh command flag")
	}
}
