package itsm

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"time"
)

type Handoff struct {
	Episode  string    `json:"episode_id"`
	Group    string    `json:"group_id"`
	Occurred time.Time `json:"occurred_at"`
}

func consume(r *Request, ev p.Event) {
	Permit(r.Peer == "alert")
	Require(OneOf(ev.Type, "alert.incident.ticket.v1", "alert.incident.recovered.v1"), "不支持的工单事件")
	v := As[Handoff](ev.Data)
	Require(IsID(v.Group) && IsID(v.Episode) && !v.Occurred.IsZero(), "事件缺少组或轮次")
	// Serialize concurrent first observations, including a recovery delivered
	// before the ticket request. The business key remains the incident UUID.
	r.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", ev.Resource)
	if ev.Type == "alert.incident.recovered.v1" {
		if !r.Exists("SELECT 1 FROM episodes WHERE incident_id=$1 AND episode_id=$2", ev.Resource, v.Episode) {
			r.Exec("INSERT INTO pending_recovery VALUES($1,$2,$3) ON CONFLICT DO NOTHING", ev.Resource, v.Episode, v.Occurred)
			return
		}
		if r.Exec("UPDATE episodes SET recovered_at=$1 WHERE incident_id=$2 AND episode_id=$3 AND recovered_at IS NULL AND occurred_at<=$1", v.Occurred, ev.Resource, v.Episode) > 0 {
			t := r.One("SELECT * FROM tickets WHERE incident_id=$1 FOR UPDATE", ev.Resource)
			record(r, t, "recovered", Str(t, "status"), "告警恢复，工单仍需人工核验", v.Episode)
		}
		return
	}
	if r.Exists("SELECT 1 FROM episodes WHERE incident_id=$1 AND episode_id=$2", ev.Resource, v.Episode) {
		return
	}
	rows := r.Rows("SELECT * FROM tickets WHERE incident_id=$1 FOR UPDATE", ev.Resource)
	var t M
	action := "episode"
	if len(rows) == 0 {
		row := r.One("SELECT * FROM routing WHERE application_group=$1 AND category IN ('fault','default') ORDER BY category='fault' DESC LIMIT 1", v.Group)
		group := Str(row, "handling_group")
		user := Str(row, "reviewer")
		Permit(eligible(r, group, "review", user) && len(handlers(r, group, "handle")) > 0)
		t = r.One(`INSERT INTO tickets(title,description,category,urgency,application_group,handling_group,reviewer,incident_id)
  VALUES($1,'请在事件中心按权限查看告警并核验处理结果','fault','high',$2,$3,$4,$5) RETURNING *`, "故障事件 "+ev.Resource[:8], v.Group, group, user, ev.Resource)
		action = "incident"
	} else {
		t = rows[0]
		Permit(t["application_group"] == v.Group)
		if t["status"] == "closed" {
			action = "recurrence"
		}
	}
	r.Exec("INSERT INTO episodes(incident_id,episode_id,occurred_at,source_event) VALUES($1,$2,$3,$4)", ev.Resource, v.Episode, v.Occurred, ev.ID)
	event := record(r, t, action, Str(t, "status"), "", v.Episode)
	if action == "recurrence" {
		r.Exec("UPDATE episodes SET reminder=$1 WHERE incident_id=$2 AND episode_id=$3", event, ev.Resource, v.Episode)
	}
	pending := r.Rows("DELETE FROM pending_recovery WHERE incident_id=$1 AND episode_id=$2 RETURNING recovered_at", ev.Resource, v.Episode)
	if len(pending) > 0 && !pending[0]["recovered_at"].(time.Time).Before(v.Occurred) {
		r.Exec("UPDATE episodes SET recovered_at=$1 WHERE incident_id=$2 AND episode_id=$3", pending[0]["recovered_at"], ev.Resource, v.Episode)
		record(r, t, "recovered", Str(t, "status"), "告警恢复，工单仍需人工核验", v.Episode)
	}
}
