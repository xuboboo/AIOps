package platform

import (
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"strings"
	"testing"
)

// The policies must stay aligned with the executors the deployment registers.
func TestAttestationPolicies(t *testing.T) {
	for module, want := range map[string][3]string{
		"automation": {"ops-worker", "ops", "execute"},
		"bastion":    {"session-gateway", "", "connect"},
		"delivery":   {"release-runner", "release", "release"},
	} {
		if got := attestationPolicies[module]; got.Executor != want[0] || got.Pool != want[1] || got.Action != want[2] {
			t.Fatal(module, got)
		}
	}
	if len(attestationPolicies) != 3 {
		t.Fatal("unexpected module can obtain certificates")
	}
}

func TestAttestedAddress(t *testing.T) {
	for _, c := range []struct {
		address string
		want    bool
	}{
		{"10.1.2.3", true}, {"172.16.0.9", true}, {"192.168.1.1", true}, {"fd00::1", true},
		{"8.8.8.8", false}, {"127.0.0.1", false}, {"169.254.169.254", false}, {"0.0.0.0", false}, {"100.64.0.1", false},
		{"fe80::1", false}, {"10.0.0.1%eth0", false}, {"fe80::1%eth0", false}, {"host.example", false}, {"", false}, {"10.0.0.1/32", false},
	} {
		if attestedAddress(c.address) != c.want {
			t.Fatal(c.address, c.want)
		}
	}
}

func TestHostKeyAndExpiry(t *testing.T) {
	for _, c := range []struct {
		key  string
		want bool
	}{
		{"SHA256:" + strings.Repeat("A", 43), true},
		{"SHA256:" + strings.Repeat("A", 42), false},
		{"SHA256:" + strings.Repeat("A", 44), false},
		{"SHA256:" + strings.Repeat("A", 42) + "=", false},
		{"sha256:" + strings.Repeat("A", 43), false},
		{"MD5:AA:BB", false}, {"", false},
		{"SHA256:AAAA AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", false},
	} {
		if hostKeyRE.MatchString(c.key) != c.want {
			t.Fatal(c.key, c.want)
		}
	}
	// An attestation never outlives the CA it was signed with.
	credential := Now().AddDate(0, 0, 12)
	if end, reason := attestExpiry(30, credential); reason != "" || !end.Equal(credential) {
		t.Fatal("attestation outlived its CA", end, reason)
	}
	far := Now().AddDate(1, 0, 0)
	if end, reason := attestExpiry(30, far); reason != "" || end.Before(Now().AddDate(0, 0, 29)) || end.After(Now().AddDate(0, 0, 31)) {
		t.Fatal(end, reason)
	}
	for _, days := range []int{0, -1, 366, 100000} {
		if _, reason := attestExpiry(days, far); reason == "" {
			t.Fatal("unbounded attestation", days)
		}
	}
	if _, reason := attestExpiry(365, far); reason != "" {
		t.Fatal(reason)
	}
}
