package itsm

import (
	"testing"
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func TestDefaultReminderPolicy(t *testing.T) {
	pol := defaultReminderPolicy()
	if pol.AckSeconds != 900 || pol.ProgressSeconds != 14400 || pol.ConfirmSeconds != 86400 || pol.EscalateSeconds != 300 {
		t.Fatalf("unexpected V1.1 defaults: %+v", pol)
	}
	if pol.Owner != "" || pol.FallbackGroup != "" {
		t.Fatalf("owner/fallback must be explicit: %+v", pol)
	}
}

func TestStageDeadlines(t *testing.T) {
	base := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	first, firstEscalation, secondEscalation := stageDeadlines(base, 900, 300)
	if !first.Equal(base.Add(15 * time.Minute)) {
		t.Fatalf("first reminder due %v", first)
	}
	if !firstEscalation.Equal(base.Add(20 * time.Minute)) {
		t.Fatalf("first escalation due %v", firstEscalation)
	}
	if !secondEscalation.Equal(base.Add(25 * time.Minute)) {
		t.Fatalf("fallback escalation due %v", secondEscalation)
	}
	if got := fallbackDeadline(first, 300, false); !got.Equal(base.Add(20 * time.Minute)) {
		t.Fatalf("fallback must move earlier when the owner step reached nobody: %v", got)
	}
	if got := fallbackDeadline(first, 300, true); !got.Equal(base.Add(25 * time.Minute)) {
		t.Fatalf("fallback after an owner notification: %v", got)
	}
}

func TestReminderDueByKind(t *testing.T) {
	now := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	base := now.Add(-time.Minute)
	pol := reminderPolicy{AckSeconds: 900, ProgressSeconds: 14400, ConfirmSeconds: 86400, EscalateSeconds: 300}

	type tc struct {
		name   string
		ticket M
		kind   string
		pol    reminderPolicy
		at     time.Time
		want   bool
	}
	cases := []tc{
		{"pending before ack threshold", M{"status": "pending", "status_at": base}, "unclaimed", pol, now, false},
		{"pending exactly at ack threshold", M{"status": "pending", "status_at": base}, "unclaimed", pol, base.Add(900 * time.Second), true},
		{"pending after ack threshold", M{"status": "pending", "status_at": base}, "unclaimed", pol, base.Add(901 * time.Second), true},
		{"processing uses progress_at", M{"status": "processing", "status_at": base.Add(-time.Hour), "progress_at": base}, "stalled", pol, now, false},
		{"processing at progress threshold", M{"status": "processing", "status_at": base.Add(-time.Hour), "progress_at": base}, "stalled", pol, base.Add(14400 * time.Second), true},
		{"confirmation before threshold", M{"status": "confirmation", "status_at": base}, "confirmation", pol, now, false},
		{"confirmation at threshold", M{"status": "confirmation", "status_at": base}, "confirmation", pol, base.Add(86400 * time.Second), true},
		{"overdue fires immediately at expected_at", M{"status": "processing", "status_at": base, "progress_at": base, "expected_at": base.Add(30 * time.Second)}, "overdue", pol, base.Add(30 * time.Second), true},
		{"overdue before expected_at", M{"status": "processing", "status_at": base, "progress_at": base, "expected_at": base.Add(30 * time.Second)}, "overdue", pol, base.Add(29 * time.Second), false},
		{"overdue closed never fires", M{"status": "closed", "expected_at": base}, "overdue", pol, now, false},
		{"overdue without expected_at never fires", M{"status": "pending", "status_at": base}, "overdue", pol, now, false},
		{"zero ack threshold disables unclaimed", M{"status": "pending", "status_at": base}, "unclaimed", reminderPolicy{AckSeconds: 0}, now, false},
		{"zero progress threshold disables stalled", M{"status": "processing", "progress_at": base}, "stalled", reminderPolicy{ProgressSeconds: 0}, now, false},
		{"pending never raises stalled", M{"status": "pending", "status_at": base, "progress_at": base}, "stalled", pol, now, false},
		{"processing never raises unclaimed", M{"status": "processing", "status_at": base, "progress_at": base}, "unclaimed", pol, now, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, due := reminderDue(c.ticket, c.pol, c.kind, c.at)
			if due != c.want {
				t.Fatalf("reminderDue() = %v, want %v (ticket=%v)", due, c.want, c.ticket)
			}
		})
	}
}

func TestReminderStateLabels(t *testing.T) {
	got := []string{
		reminderState("unclaimed", "remind"),
		reminderState("stalled", "owner"),
		reminderState("confirmation", "fallback"),
		reminderState("overdue", "remind"),
	}
	want := []string{"未领取提醒", "处理中无进展升级", "待确认升级兜底", "超过期望完成时间提醒"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("state[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestPolicyFromRowAndIntAt(t *testing.T) {
	row := M{
		"ack_seconds":      int32(1),
		"progress_seconds": int64(2),
		"confirm_seconds":  int32(0),
		"escalate_seconds": int32(3),
		"owner":            "11111111-1111-1111-1111-111111111111",
		"fallback_group":   "",
	}
	pol := policyFromRow(row)
	if pol.AckSeconds != 1 || pol.ProgressSeconds != 2 || pol.ConfirmSeconds != 0 || pol.EscalateSeconds != 3 {
		t.Fatalf("policyFromRow lost integers: %+v", pol)
	}
	if pol.Owner == "" || pol.FallbackGroup != "" {
		t.Fatalf("policyFromRow lost strings: %+v", pol)
	}
	if intAt(M{"x": float64(7)}, "x") != 7 || intAt(M{}, "x") != 0 {
		t.Fatal("intAt conversion failed")
	}
}
