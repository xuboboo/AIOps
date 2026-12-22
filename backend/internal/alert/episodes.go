package alert

import (
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func logStep(r *Request, i, e M, action, note string) string {
	id := NewID()
	r.Exec("INSERT INTO timeline(event_id,incident_id,episode_id,actor,action,note,snapshot) VALUES($1,$2,$3,$4,$5,$6,$7)", id, i["id"], e["id"], r.Subject, action, note, e)
	return id
}
func notify(r *Request, rule Record, i, e M, action string) {
	id := Str(i, "id")
	label := "告警触发"
	switch action {
	case "recovered":
		label = "告警恢复"
	case "escalate":
		label = "超时未确认"
	case "assign":
		label = "告警转派"
	}
	user := ""
	if action == "assign" {
		user = Str(e, "handler")
	}
	a := p.Audience{Item: r.Item("rule", "read", rule.ID), Group: rule.Group, Subject: user}
	event := logStep(r, i, e, "notify", label)
	r.Notify(id, event, a, append([]string{"inbox"}, Strings(rule.Data, "channels")...), "AL-"+id[:8], label, "/alert/incidents?id="+id)
	failed := !r.Exists("SELECT 1 FROM notice_queue WHERE event_id=$1", event)
	if failed {
		logStep(r, i, e, "route_error", "没有匹配的授权接收人")
	}
	r.Exec("UPDATE episodes SET route_error=$1 WHERE id=$2", failed, e["id"])
}
func handoff(r *Request, i, e M, recovered bool) {
	kind := "incident.ticket"
	at := e["since"]
	if recovered {
		kind = "incident.recovered"
		at = e["recovered_at"]
	}
	r.Emit("event", kind, Str(i, "id"), M{"episode_id": e["id"], "group_id": i["group_id"], "occurred_at": at})
}
func resolve(r *Request, rule Record, i, e M, end time.Time, note string) M {
	Check(!end.Before(e["since"].(time.Time)), "恢复时间早于本轮开始")
	e = r.One("UPDATE episodes SET recovered_at=$1,revision=revision+1,muted_until=NULL WHERE id=$2 AND recovered_at IS NULL RETURNING *", end, e["id"])
	logStep(r, i, e, "recover", note)
	r.Exec(`UPDATE notice_queue q SET status='expired' WHERE q.resource_id=$1 AND q.status IN ('failed','pending')
 AND EXISTS(SELECT 1 FROM timeline t WHERE t.episode_id=$2 AND t.event_id=q.event_id)`, i["id"], e["id"])
	if r.Exists("SELECT 1 FROM timeline WHERE episode_id=$1 AND action='notify'", e["id"]) {
		notify(r, rule, i, e, "recovered")
	}
	if i["linked"] == true {
		handoff(r, i, e, true)
	}
	return e
}
func silenceEnd(r *Request, id string) *time.Time {
	var stamp *time.Time
	Must(r.Row("SELECT max(ends_at) FROM silences WHERE rule_id=$1 AND cancelled_at IS NULL AND starts_at<=now() AND ends_at>now()", id).Scan(&stamp))
	return stamp
}
func applyObservation(r *Request, s, rule Record, sig Observation) (string, string, string) {
	key := r.Key(s.ID, sig.Environment, sig.Target, rule.ID, sig.Dimension)
	r.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", key)
	rows := r.Rows("SELECT * FROM incidents WHERE identity=$1 FOR UPDATE", key)
	var i M
	if len(rows) == 0 {
		if sig.Status == "resolved" {
			return "", "", "未找到对应触发，待核验"
		}
		i = r.One(`INSERT INTO incidents(rule_id,source_id,group_id,target,environment,dimension,identity)
 VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING *`, rule.ID, s.ID, s.Group, sig.Target, sig.Environment, sig.Dimension, key)
	} else {
		i = rows[0]
	}
	id := Str(i, "id")
	existing := r.Rows("SELECT * FROM episodes WHERE incident_id=$1 AND since=$2 FOR UPDATE", id, sig.Started)
	if len(existing) > 0 {
		e := existing[0]
		if e["recovered_at"] != nil {
			logStep(r, i, e, "late", "历史轮次已恢复，忽略重复或迟到信号")
		} else if sig.Status == "resolved" {
			resolve(r, rule, i, e, sig.Ended, "来源确认恢复")
		} else {
			last := sig.Observed
			if last.IsZero() {
				last = Now()
			}
			e = r.One(`UPDATE episodes SET count=count+1,revision=revision+1,value=CASE WHEN $1>=last_seen THEN coalesce($2,value) ELSE value END,
    last_seen=greatest($1,last_seen) WHERE id=$3 RETURNING *`, last, sig.Value, e["id"])
			logStep(r, i, e, "repeat", "同轮持续触发")
		}
		return id, Str(e, "id"), ""
	}
	if sig.Status == "resolved" {
		return "", "", "未找到相同起始时间的轮次"
	}
	if r.Exists("SELECT 1 FROM episodes WHERE incident_id=$1 AND (recovered_at IS NULL OR recovered_at>$2)", id, sig.Started) {
		return "", "", "轮次重叠，需人工核验"
	}
	last := sig.Observed
	if last.IsZero() {
		last = sig.Started
	}
	muted := silenceEnd(r, rule.ID)
	e := r.One(`INSERT INTO episodes(incident_id,since,last_seen,value,severity,muted_until) VALUES($1,$2,$3,$4,$5,$6) RETURNING *`, id, sig.Started, last, sig.Value, rule.Data["severity"], muted)
	logStep(r, i, e, "fire", "收到触发信号")
	if muted != nil {
		logStep(r, i, e, "mute", "匹配规则静默窗口")
	} else {
		notify(r, rule, i, e, "fire")
	}
	if i["linked"] == true {
		handoff(r, i, e, false)
	}
	return id, Str(e, "id"), ""
}

func scheduled(s *Server) {
	for s.Context().Err() == nil {
		select {
		case <-s.Context().Done():
			return
		case <-time.After(5 * time.Second):
		}
		Background(func() {
			r := s.Background()
			if !s.Config.Ready(r) {
				return
			}
			for _, entry := range r.Rows(`SELECT i.id FROM incidents i JOIN episodes e ON e.incident_id=i.id
    JOIN records v ON i.rule_id=v.id AND v.state='active' JOIN records src ON i.source_id=src.id AND src.state='active'
    WHERE e.recovered_at IS NULL AND e.ack_at IS NULL AND
    NOT EXISTS(SELECT 1 FROM silences m WHERE m.rule_id=v.id AND m.cancelled_at IS NULL AND m.starts_at<=now() AND m.ends_at>now())
    AND (e.muted_until IS NOT NULL OR (e.escalated_at IS NULL AND (v.data->>'escalation_minutes')::int>0
     AND e.received_at+make_interval(mins=>(v.data->>'escalation_minutes')::int)<=now())) ORDER BY e.received_at LIMIT 100`) {
				r.TX(func() any {
					inc := r.One("SELECT * FROM incidents WHERE id=$1 FOR UPDATE", entry["id"])
					v := r.Fetch("rule", Str(inc, "rule_id"), false)
					seq := r.Rows("SELECT * FROM episodes WHERE incident_id=$1 AND recovered_at IS NULL AND ack_at IS NULL FOR UPDATE", entry["id"])
					if len(seq) == 0 || v.State != "active" {
						return nil
					}
					e := seq[0]
					if silenceEnd(r, v.ID) != nil {
						return nil
					}
					if e["muted_until"] != nil {
						r.Exec("UPDATE episodes SET muted_until=NULL WHERE id=$1", e["id"])
						notify(r, v, inc, e, "fire")
					} else if e["escalated_at"] == nil {
						r.Exec("UPDATE episodes SET escalated_at=now() WHERE id=$1", e["id"])
						notify(r, v, inc, e, "escalate")
					}
					return nil
				})
			}
		})
	}
}
