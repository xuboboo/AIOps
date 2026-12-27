package alert

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"time"
)

// Only the last revision actually visible at the cutoff is eligible. Never use
// a present-day recovery timestamp or a current operator's free-text note.
func evidence(r *Request) any {
	stamp := func(k string) time.Time {
		t, e := time.Parse(time.RFC3339Nano, r.Query(k))
		Require(e == nil, "证据查询需要有效时间窗")
		return t.UTC()
	}
	at, from, until := stamp("as_of"), stamp("from"), stamp("until")
	target := r.Query("target_id")
	Require(IsID(target) && !at.After(Now()) && from.Before(until) && !until.After(at) && until.Sub(from) <= 24*time.Hour, "证据窗口无效")
	seq := r.Filter(r.Candidates([]string{"rule"}, "data->>'target_id'=$2", target), "read")
	ids := []string{}
	rules := map[string]Record{}
	for _, v := range seq {
		hist, ok := r.At(v, at)
		if !ok || hist.Data["target_id"] != target || hist.Group != v.Group {
			continue
		}
		ids = append(ids, v.ID)
		rules[v.ID] = hist
	}
	rows := r.Rows(`WITH known AS (
 SELECT DISTINCT ON(t.episode_id) t.episode_id,t.event_id,t.at,t.incident_id,i.rule_id,t.snapshot
 FROM incidents i JOIN timeline t ON t.incident_id=i.id
 WHERE i.rule_id=ANY($1::text[]) AND t.at<=$2 AND i.target=$3
 ORDER BY t.episode_id,t.at DESC,t.event_id DESC)
 SELECT * FROM known WHERE (snapshot->>'since')::timestamptz<$4
 AND ((snapshot->>'recovered_at') IS NULL OR (snapshot->>'recovered_at')::timestamptz>=$5)
 ORDER BY (snapshot->>'since')::timestamptz DESC,episode_id`, ids, at, target, until, from)
	out := []M{}
	for _, row := range rows {
		snapshot := row["snapshot"].(M)
		v := rules[Str(row, "rule_id")]
		out = append(out, M{"incident_id": row["incident_id"], "episode_id": row["episode_id"], "event_id": row["event_id"],
			"target_id": target, "rule_id": v.ID, "version": snapshot["revision"], "rule_version": v.Revision,
			"episode_rule_version": snapshot["rule_version"], "recurrence_window_seconds": snapshot["recurrence_window_seconds"],
			"metric": v.Data["metric"], "unit": v.Data["unit"], "threshold": v.Data["threshold"], "operator": v.Data["operator"],
			"environment": v.Data["environment"], "severity": snapshot["severity"], "occurred_at": snapshot["since"],
			"observed_at": snapshot["last_seen"], "available_at": row["at"], "recovered_at": snapshot["recovered_at"],
			"count": snapshot["count"], "value": snapshot["value"]})
	}
	return r.List(out)
}
