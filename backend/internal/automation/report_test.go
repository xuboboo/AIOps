package automation

import (
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"testing"
)

func TestAssessment(t *testing.T) {
	for _, tc := range []struct {
		check string
		value int64
		want  string
	}{
		{"space", 79, "normal"}, {"space", 80, "warning"}, {"space", 90, "critical"}, {"space", 101, "unverified"},
		{"uptime", 299, "warning"}, {"uptime", 300, "normal"}, {"health", 1, "normal"}, {"health", 0, "unverified"},
	} {
		step := M{"check_name": tc.check, "value": tc.value, "state": "succeeded"}
		if got := assessment(step); got != tc.want {
			t.Fatal(step, got)
		}
		step["state"] = "failed"
		if assessment(step) != "unverified" {
			t.Fatal("failed reading trusted")
		}
	}
	for _, tc := range [][3]string{
		{"warning", "critical", "persistent"}, {"normal", "warning", "new"}, {"critical", "normal", "recovered"},
		{"unverified", "normal", "baseline"}, {"critical", "unverified", "unverified"},
	} {
		if change(tc[0], tc[1]) != tc[2] {
			t.Fatal(tc)
		}
	}
}
