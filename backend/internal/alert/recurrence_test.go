package alert

import (
	"testing"
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func TestDecideRecurrenceWindowBoundaries(t *testing.T) {
	recovered := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name    string
		gap     time.Duration
		window  int
		outcome string
		pending bool
	}{
		{"23h inside default 24h window", 23 * time.Hour, 86400, recurrenceReuse, false},
		{"24h minus 1s is still inside", 24*time.Hour - time.Second, 86400, recurrenceReuse, false},
		{"24h minus 1ns is still inside", 24*time.Hour - time.Nanosecond, 86400, recurrenceReuse, false},
		{"24h exactly is at the boundary and opens a new incident", 24 * time.Hour, 86400, recurrenceNew, false},
		{"24h plus 1ns is outside", 24*time.Hour + time.Nanosecond, 86400, recurrenceNew, false},
		{"24h plus 1s is outside", 24*time.Hour + time.Second, 86400, recurrenceNew, false},
		{"2h minus 1s inside a 2h jitter window", 2*time.Hour - time.Second, 7200, recurrenceReuse, false},
		{"2h exactly outside a 2h jitter window", 2 * time.Hour, 7200, recurrenceNew, false},
		{"72h minus 1s inside a 72h core window", 72*time.Hour - time.Second, 72 * 3600, recurrenceReuse, false},
		{"72h exactly outside a 72h core window", 72 * time.Hour, 72 * 3600, recurrenceNew, false},
		{"W=0 with a zero gap opens a new incident", 0, 0, recurrenceNew, false},
		{"W=0 with a 1ns gap opens a new incident", time.Nanosecond, 0, recurrenceNew, false},
		{"W=0 with a long gap opens a new incident", 100 * time.Hour, 0, recurrenceNew, false},
		{"negative gap is pending even inside the window", -time.Second, 86400, recurrencePending, true},
		{"negative gap is pending even when W=0", -time.Nanosecond, 0, recurrencePending, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			started := recovered.Add(tc.gap)
			outcome, reason := decideRecurrence(started, &recovered, tc.window)
			if outcome != tc.outcome {
				t.Fatalf("decideRecurrence(gap=%s,W=%d) outcome=%q reason=%q; want %q", tc.gap, tc.window, outcome, reason, tc.outcome)
			}
			if tc.pending && reason == "" {
				t.Fatal("a pending decision must carry a verification reason")
			}
			if !tc.pending && reason != "" {
				t.Fatalf("unexpected verification reason %q for outcome %q", reason, outcome)
			}
		})
	}

	if outcome, reason := decideRecurrence(recovered, nil, 86400); outcome != recurrencePending || reason == "" {
		t.Fatalf("an open previous round must stay pending, got outcome=%q reason=%q", outcome, reason)
	}
}

func TestRecurrenceWindowDefaultsAndZero(t *testing.T) {
	if got := RuleRecurrenceWindow(M{}); got != DefaultRecurrenceWindowSeconds {
		t.Fatalf("missing W: got %d, want default %d", got, DefaultRecurrenceWindowSeconds)
	}
	if got := RuleRecurrenceWindow(M{"recurrence_window_seconds": nil}); got != DefaultRecurrenceWindowSeconds {
		t.Fatalf("nil W: got %d, want default %d", got, DefaultRecurrenceWindowSeconds)
	}
	if got := RuleRecurrenceWindow(M{"recurrence_window_seconds": 0}); got != 0 {
		t.Fatalf("explicit W=0 must not fall back to default, got %d", got)
	}
	if got := RuleRecurrenceWindow(M{"recurrence_window_seconds": int32(0)}); got != 0 {
		t.Fatalf("pgx-style int32 W=0 must be preserved, got %d", got)
	}
	if got := RuleRecurrenceWindow(M{"recurrence_window_seconds": float64(86400)}); got != 86400 {
		t.Fatalf("jsonb-style W: got %d, want 86400", got)
	}
	if got := RuleRecurrenceWindow(M{"recurrence_window_seconds": int64(7200)}); got != 7200 {
		t.Fatalf("int64 W: got %d, want 7200", got)
	}
	if got := RuleRecurrenceWindow(M{"recurrence_window_seconds": -1}); got != DefaultRecurrenceWindowSeconds {
		t.Fatalf("malformed negative W must fall back to the default, got %d", got)
	}
	if got := RuleSemanticVersion(M{}); got != 1 {
		t.Fatalf("legacy rule semantic epoch: got %d, want 1", got)
	}
	if got := RuleSemanticVersion(M{"semantic_version": int32(7)}); got != 7 {
		t.Fatalf("stored semantic epoch: got %d, want 7", got)
	}
}

func baseRule() M {
	return M{
		"source_id": "source-1", "environment": "prod", "external_id": "host-load",
		"target_id": "target-1", "dimension": "mount-root", "metric": "system.cpu",
		"unit": "%", "operator": "gt", "threshold": 90.0, "recovery": 75.0,
		"duration_seconds": 300.0, "severity": "critical", "business_id": "business-1",
		"channels": []string{"inbox"}, "escalation_minutes": 0.0,
		"recurrence_window_seconds": 86400.0, "mode": "receive_only",
		"semantic_version": 1.0,
	}
}

func TestSemanticFingerprintIgnoresNotificationAndWindowEdits(t *testing.T) {
	base := baseRule()
	want := semanticFingerprint(base)
	variants := map[string]func(M){
		"channels changed":   func(m M) { m["channels"] = []string{"inbox", "webhook-1"} },
		"escalation changed": func(m M) { m["escalation_minutes"] = 15.0 },
		"window changed":     func(m M) { m["recurrence_window_seconds"] = 0.0 },
		"window missing":     func(m M) { delete(m, "recurrence_window_seconds") },
		"runtime silences":   func(m M) { m["silences"] = []M{{"id": "silence-1"}} },
		"runtime delivery":   func(m M) { m["delivery_active"] = true },
		"numeric int form":   func(m M) { m["threshold"] = 90; m["duration_seconds"] = 300 },
		"semantic version":   func(m M) { m["semantic_version"] = 5.0; m["semantic_hash"] = "stale" },
	}
	for name, mutate := range variants {
		t.Run(name, func(t *testing.T) {
			m := cloneM(base)
			mutate(m)
			if got := semanticFingerprint(m); got != want {
				t.Fatalf("non-semantic variation %q changed the semantic fingerprint", name)
			}
		})
	}
}

func TestSemanticFingerprintChangesOnRuleMeaning(t *testing.T) {
	base := baseRule()
	want := semanticFingerprint(base)
	changes := map[string]any{
		"source_id": "source-2", "environment": "staging", "external_id": "other-rule",
		"target_id": "target-2", "dimension": "mount-data", "metric": "system.mem",
		"unit": "ms", "operator": "lt", "threshold": 91.0, "recovery": 70.0,
		"duration_seconds": 301.0, "severity": "warning", "business_id": "business-2",
	}
	for field, value := range changes {
		t.Run(field, func(t *testing.T) {
			m := cloneM(base)
			m[field] = value
			if semanticFingerprint(m) == want {
				t.Fatalf("semantic field %q did not change the fingerprint", field)
			}
		})
	}
	empty := cloneM(base)
	delete(empty, "business_id")
	if semanticFingerprint(empty) == want {
		t.Fatal("removing an optional business must still count as a semantic change")
	}
}

func TestStampRuleSemanticsFreezesEpoch(t *testing.T) {
	old := baseRule()
	old["semantic_version"] = 1.0

	// A W / channel edit keeps the semantic epoch even though the rule record
	// version (revision) is incremented by Save.
	nonSemantic := cloneM(old)
	nonSemantic["channels"] = []string{"inbox", "webhook-1"}
	nonSemantic["recurrence_window_seconds"] = 0.0
	stampRuleSemantics(old, nonSemantic)
	if got := RuleSemanticVersion(nonSemantic); got != 1 {
		t.Fatalf("non-semantic edit bumped semantic epoch to %d", got)
	}
	if Str(nonSemantic, "semantic_hash") != semanticFingerprint(nonSemantic) {
		t.Fatal("semantic hash was not stamped")
	}

	// A threshold edit starts a new epoch.
	semantic := cloneM(old)
	semantic["threshold"] = 95.0
	stampRuleSemantics(old, semantic)
	if got := RuleSemanticVersion(semantic); got != 2 {
		t.Fatalf("semantic edit produced epoch %d, want 2", got)
	}

	// Another non-semantic edit after that keeps epoch 2.
	after := cloneM(semantic)
	after["recurrence_window_seconds"] = 3600.0
	stampRuleSemantics(semantic, after)
	if got := RuleSemanticVersion(after); got != 2 {
		t.Fatalf("window edit after semantic edit produced epoch %d, want 2", got)
	}

	// Editing the semantic value back to the old value must NOT reuse epoch 1:
	// an epoch is monotonic so an old incident can never be resurrected.
	reverted := cloneM(after)
	reverted["threshold"] = 90.0
	stampRuleSemantics(after, reverted)
	if got := RuleSemanticVersion(reverted); got != 3 {
		t.Fatalf("reverting a semantic edit produced epoch %d, want 3", got)
	}

	// Legacy rule data with no semantic epoch: W edit initialises epoch 1,
	// semantic edit starts epoch 2.
	legacy := M{"source_id": "source-1", "target_id": "target-1", "external_id": "host-load", "metric": "system.cpu", "threshold": 90.0, "duration_seconds": 300.0, "severity": "critical"}
	legacyWindow := cloneM(legacy)
	legacyWindow["recurrence_window_seconds"] = 7200.0
	stampRuleSemantics(legacy, legacyWindow)
	if got := RuleSemanticVersion(legacyWindow); got != 1 {
		t.Fatalf("legacy non-semantic edit produced epoch %d, want 1", got)
	}
	legacySemantic := cloneM(legacy)
	legacySemantic["threshold"] = 80.0
	stampRuleSemantics(legacy, legacySemantic)
	if got := RuleSemanticVersion(legacySemantic); got != 2 {
		t.Fatalf("legacy semantic edit produced epoch %d, want 2", got)
	}
}
