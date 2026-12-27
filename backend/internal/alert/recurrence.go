package alert

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

// R18: every rule version fixes a recurrence window W. A rule version also
// carries a semantic epoch: only edits that change the meaning of the rule
// (its identity, scope or condition) start a new epoch; notification channels,
// escalation settings and W itself do not.
const (
	DefaultRecurrenceWindowSeconds = 24 * 60 * 60
	MaxRecurrenceWindowSeconds     = 366 * 24 * 60 * 60
)

// Outcomes of comparing a firing observation with the latest recovered round
// of its candidate incident.
const (
	recurrenceNew     = "new"
	recurrenceReuse   = "reuse"
	recurrencePending = "pending"
)

// semanticRuleFields is deliberately an allow-list. Runtime attributes added
// while rendering a rule (silences, delivery_active, ...) must never alter the
// rule's semantic identity.
//
// Semantic fields are source, environment, external rule id, target, stable
// dimension, metric, unit, operator, threshold, recovery threshold, duration,
// severity and business. Notification channels, escalation_minutes and the
// recurrence window are versioned in the record but do not reset an incident.
func semanticFingerprint(data M) string {
	num := func(k string) float64 {
		v, _ := numberValue(data[k])
		return v
	}
	return Hash(string(JSON([]any{
		Str(data, "source_id"), Str(data, "environment"), Str(data, "external_id"),
		Str(data, "target_id"), Str(data, "dimension"), Str(data, "metric"),
		Str(data, "unit"), Str(data, "operator"), num("threshold"), num("recovery"),
		num("duration_seconds"), Str(data, "severity"), Str(data, "business_id"),
	})))
}

// RuleRecurrenceWindow returns the W fixed by a rule version (or by an episode
// row). A missing value on a legacy record falls back to the recommended 24h
// default. An explicit zero is meaningful: every recovered round is closed for
// recurrence purposes and the next firing opens a new incident.
func RuleRecurrenceWindow(data M) int {
	v, ok := numberValue(data["recurrence_window_seconds"])
	if !ok || v < 0 || v > float64(MaxRecurrenceWindowSeconds) {
		return DefaultRecurrenceWindowSeconds
	}
	return int(v)
}

// RuleSemanticVersion returns the semantic epoch recorded in a rule version.
// Legacy rules start at epoch 1.
func RuleSemanticVersion(data M) int {
	if v, ok := numberValue(data["semantic_version"]); ok && v >= 1 {
		return int(v)
	}
	return 1
}

// stampRuleSemantics records the semantic epoch of an edited rule. A semantic
// change strictly increases the epoch (never reuses an old one, even when the
// rule is edited back to an older shape); a non-semantic change keeps it.
func stampRuleSemantics(oldData, next M) {
	hash := semanticFingerprint(next)
	if hash != semanticFingerprint(oldData) {
		next["semantic_version"] = RuleSemanticVersion(oldData) + 1
	} else if _, ok := next["semantic_version"]; !ok {
		next["semantic_version"] = RuleSemanticVersion(oldData)
	}
	next["semantic_hash"] = hash
}

// decideRecurrence is the pure R18 window rule. It is called only after an
// observation with a new source start time was matched to the latest round of
// an incident that belongs to the current rule semantic epoch.
//
//   - no previous recovery: a round is still open -> pending verification
//   - negative gap: untrusted ordering -> pending verification, never a new round
//   - W == 0: every firing after a recovery opens a new incident
//   - 0 <= gap < W: reuse incident_id and append a new episode
//   - gap >= W: open a new incident and episode
func decideRecurrence(started time.Time, recoveredAt *time.Time, windowSeconds int) (string, string) {
	if recoveredAt == nil {
		return recurrencePending, "轮次重叠，需人工核验"
	}
	gap := started.Sub(*recoveredAt)
	if gap < 0 {
		return recurrencePending, "时间不可信，需人工核验"
	}
	if windowSeconds <= 0 {
		return recurrenceNew, ""
	}
	if gap < time.Duration(windowSeconds)*time.Second {
		return recurrenceReuse, ""
	}
	return recurrenceNew, ""
}

// numberValue normalises numbers coming from request structs, Go maps, JSONB
// (float64) and pgx rows (int32/int64) without losing exact integers.
func numberValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func intField(data M, key string, fallback int) int {
	if v, ok := numberValue(data[key]); ok {
		return int(v)
	}
	return fallback
}

func cloneM(in M) M {
	out := make(M, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
