package automation

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

// Execution status and resource health are independent. A missing value never
// clears a previous finding. Only compare readings from the same target.
func assessment(step M) string {
	if step["state"] != "succeeded" || step["value"] == nil {
		return "unverified"
	}
	value, ok := step["value"].(int64)
	if !ok || value < 0 {
		return "unverified"
	}
	switch step["check_name"] {
	case "space":
		if value > 100 {
			return "unverified"
		}
		if value >= 90 {
			return "critical"
		}
		if value >= 80 {
			return "warning"
		}
	case "health":
		if value != 1 {
			return "unverified"
		}
	case "uptime":
		if value < 300 {
			return "warning"
		}
	default:
		return "unverified"
	}
	return "normal"
}

func change(before, after string) string {
	switch {
	case after == "unverified":
		return "unverified"
	case before == "" || before == "unverified":
		return "baseline"
	case before == "normal" && after == "normal":
		return "stable"
	case before == "normal":
		return "new"
	case after == "normal":
		return "recovered"
	default:
		return "persistent"
	}
}

func compare(r *Request, row M, steps []M) {
	if row["ended_at"] == nil {
		return
	}
	previous := map[string]M{}
	key := func(s M) string { return Str(s, "server_id") + "/" + Str(s, "check_name") }
	// Use the most recent authorized completed run, never a hidden run as baseline.
	rows := r.Rows(`SELECT * FROM jobs WHERE group_id=$1 AND template_id=$2 AND ended_at<=$3
 AND state IN ('succeeded','partial','failed','timeout','unknown')
 AND snapshot->'parameters'->>'purpose'=$4 ORDER BY ended_at DESC,id DESC LIMIT 20`,
		row["group_id"], row["template_id"], row["created_at"], planOf(row).Spec.Purpose)
	for _, prior := range rows {
		if !visibleJob(r, prior) {
			continue
		}
		row["baseline"] = M{"id": prior["id"], "ended_at": prior["ended_at"], "version": prior["version"]}
		for _, s := range r.Rows("SELECT * FROM outcomes WHERE job_id=$1", prior["id"]) {
			previous[key(s)] = s
		}
		break
	}
	for _, s := range steps {
		current := assessment(s)
		old := previous[key(s)]
		s["assessment"] = current
		s["previous_value"] = old["value"]
		s["change"] = change(assessment(old), current)
	}
}
