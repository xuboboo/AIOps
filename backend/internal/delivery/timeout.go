package delivery

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"time"
)

func timeoutPolicy(r *Request) any {
	var in struct {
		Seconds int    `json:"threshold_seconds"`
		Rule    string `json:"rule_id"`
	}
	input(r, &in)
	v := project(r, "manage")
	if in.Seconds == 0 {
		r.Exec("UPDATE distribution SET threshold_seconds=0,rule_id=NULL,rule_key=NULL,policy_at=NULL WHERE id=$1", v.ID)
		return M{"enabled": false}
	}
	Require(IsID(in.Rule) && in.Seconds >= 5 && in.Seconds <= 31536000, "需要 5 秒至一年之间的阈值和关联规则")
	var rule Record
	r.Read("alert", "/rules/"+in.Rule, &rule)
	Permit(rule.State == "active" && rule.Group == v.Group && rule.Data["target_id"] == v.ID && rule.Data["environment"] == v.Data["environment"] &&
		rule.Data["metric"] == "ota_timeout" && rule.Data["dimension"] == "terminal" && rule.Data["delivery_active"] == true)
	r.Exec(`UPDATE distribution SET threshold_seconds=$2,rule_id=$3,rule_key=$4,policy_at=now() WHERE id=$1`, v.ID, in.Seconds, in.Rule, rule.Data["external_id"])
	return M{"enabled": true}
}
func contact(r *Request, v Record, d M) {
	r.Exec("UPDATE devices SET last_contact=clock_timestamp(),round_start=NULL,round_key=NULL,round_rule=NULL WHERE id=$1", d["id"])
	if start, ok := d["round_start"].(time.Time); ok {
		now := Now()
		r.Emit("event", "ota.recovered", Str(d, "id"), M{"target_id": v.ID, "external_id": d["round_key"], "rule_id": d["round_rule"], "environment": v.Data["environment"],
			"dimension": d["id"], "status": "resolved", "startsAt": start, "endsAt": now, "observed_at": now})
	}
}
func sweepOTA(s *Server) {
	r := s.Background()
	r.TX(func() any {
		for _, row := range r.Rows(`SELECT d.id,t.environment,d.project_id,p.rule_key,p.rule_id FROM devices d JOIN distribution p ON p.id=d.project_id
    JOIN records term ON term.id=d.id
    JOIN (SELECT id,data->>'environment' environment FROM records WHERE kind='ota' AND state='active') t ON t.id=d.project_id
    WHERE term.state='active' AND p.threshold_seconds>0 AND d.round_start IS NULL AND
    greatest(p.policy_at,p.enabled_since,d.enabled_since,d.last_contact)+make_interval(secs=>p.threshold_seconds)<=now()
    ORDER BY d.id LIMIT 50 FOR UPDATE OF d,p SKIP LOCKED`) {
			at := Now().Truncate(time.Microsecond)
			r.Exec("UPDATE devices SET round_start=$1,round_key=$2,round_rule=$4 WHERE id=$3", at, row["rule_key"], row["id"], row["rule_id"])
			r.Emit("event", "ota.timeout", Str(row, "id"), M{"target_id": row["project_id"], "external_id": row["rule_key"], "rule_id": row["rule_id"],
				"environment": row["environment"], "dimension": row["id"], "status": "firing", "startsAt": at, "observed_at": at})
		}
		return nil
	})
}
