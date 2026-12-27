package alert

import (
	"slices"
	"strings"
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func state(e M) string {
	if e["closed_at"] != nil {
		return "closed"
	}
	if e["recovered_at"] != nil {
		return "recovered"
	}
	if e["ack_at"] != nil {
		return "acknowledged"
	}
	return "unacknowledged"
}

func render(i, e M, rule Record) M {
	delete(i, "identity")
	i["state"] = state(e)
	i["episode"] = e
	i["name"] = rule.Name
	for _, k := range []string{"threshold", "metric", "operator", "unit", "business_id", "duration_seconds", "recurrence_window_seconds"} {
		i[k] = rule.Data[k]
	}
	return i
}
func list(r *Request) any {
	q := r.Query
	seq := r.Filter(r.Candidates([]string{"rule"}, "TRUE"), "read")
	ids := []string{}
	rules := map[string]Record{}
	for _, v := range seq {
		ids = append(ids, v.ID)
		rules[v.ID] = v
	}
	out := []M{}
	summary := map[string]int{"active": 0, "acknowledged": 0, "unacknowledged": 0, "recovered": 0, "closed": 0, "failed": 0}
	var start, end *time.Time
	for key, ptr := range map[string]**time.Time{"from": &start, "until": &end} {
		if q(key) != "" {
			t, e := time.Parse(time.RFC3339, q(key))
			Require(e == nil, "日期格式无效")
			*ptr = &t
		}
	}
	rows := r.Rows(`SELECT i.*,to_jsonb(e) AS episode,
 EXISTS(SELECT 1 FROM notice_queue n JOIN timeline t ON t.event_id=n.event_id WHERE t.episode_id=e.id AND n.status='failed') AS failed
 FROM incidents i JOIN episodes e ON e.incident_id=i.id WHERE i.rule_id=ANY($1::text[])
 AND ($2='' OR i.source_id=$2) AND ($3='' OR i.environment=$3) AND ($4='' OR i.target=$4)
 AND ($5='' OR e.severity=$5) AND ($6='' OR e.handler=$6) AND ($7::timestamptz IS NULL OR e.since>=$7)
 AND ($8::timestamptz IS NULL OR e.since<$8) ORDER BY e.last_seen DESC,e.id`, ids, q("source_id"), q("environment"), q("target_id"), q("severity"), q("handler"), start, end)
	for _, i := range rows {
		v := rules[Str(i, "rule_id")]
		e := i["episode"].(M)
		if q("business_id") != "" && v.Data["business_id"] != q("business_id") {
			continue
		}
		if q("q") != "" && !strings.Contains(strings.ToLower(v.Name+" "+Str(i, "dimension")+" "+Str(i, "id")+" "+Str(i, "target")), strings.ToLower(q("q"))) {
			continue
		}
		key := state(e)
		active := e["recovered_at"] == nil
		summary[key]++
		if active {
			summary["active"]++
		}
		failed := i["failed"] == true || e["route_error"] == true
		if failed {
			summary["failed"]++
		}
		if q("state") != "" && q("state") != key && !(q("state") == "active" && active) && !(q("state") == "failed" && failed) {
			continue
		}
		out = append(out, render(i, e, v))
	}
	result := r.List(out)
	result["summary"] = summary
	return result
}
func detail(r *Request) any {
	i := r.One("SELECT * FROM incidents WHERE id=$1", r.Resource)
	rule := r.Get("rule", Str(i, "rule_id"), "read")
	var cutoff = time.Now().UTC()
	if q := r.Query("as_of"); q != "" {
		var e error
		cutoff, e = time.Parse(time.RFC3339Nano, q)
		Require(e == nil && !cutoff.After(Now()), "分析时间无效")
		hist, ok := r.At(rule, cutoff)
		Visible(ok)
		rule = hist
	}
	rows := r.Rows(`SELECT DISTINCT ON(e.id) e.id,e.since,t.snapshot FROM timeline t JOIN episodes e ON e.id=t.episode_id
 WHERE t.incident_id=$1 AND t.at<=$2 AND e.since<=$2 ORDER BY e.id,e.since DESC,t.at DESC`, r.Resource, cutoff)
	Visible(len(rows) > 0)
	var episodes []M
	var current M
	var newest time.Time
	for _, row := range rows {
		snapshot := row["snapshot"].(M)
		episodes = append(episodes, snapshot)
		if r.Query("episode_id") == row["id"] || r.Query("episode_id") == "" && row["since"].(time.Time).After(newest) {
			current = snapshot
			newest = row["since"].(time.Time)
		}
	}
	Visible(current != nil)
	i["episodes"] = episodes
	i["timeline"] = r.Rows(`SELECT event_id,episode_id,actor,action,at,note FROM timeline WHERE incident_id=$1 AND at<=$2 ORDER BY at,event_id`, r.Resource, cutoff)
	if r.Query("as_of") == "" {
		i["notifications"] = r.Notices(r.Resource)
		i["operators"] = r.Recipients(r.Item("rule", "respond", rule.ID), rule.Group, "")
	} else {
		delete(i, "linked")
		for _, step := range i["timeline"].([]M) {
			delete(step, "note")
			delete(step, "actor")
		}
	}
	return render(i, current, rule)
}
func disposition(r *Request) any {
	var v struct {
		Action, Note, Handler string
		Episode               string `json:"episode_id"`
		Revision              int32
	}
	r.Bind(&v)
	i := r.One("SELECT * FROM incidents WHERE id=$1 FOR UPDATE", r.Resource)
	rule := r.Get("rule", Str(i, "rule_id"), "read")
	action := "respond"
	if v.Action == "ticket" {
		action = "ticket"
	}
	d := r.Joint(r.Item("rule", "read", rule.ID), r.Item("rule", action, rule.ID))
	Permit(slices.Contains(d.Groups, rule.Group))
	e := r.One("SELECT * FROM episodes WHERE id=$1 AND incident_id=$2 FOR UPDATE", v.Episode, r.Resource)
	Check(e["revision"] == v.Revision, "事件已更新，请刷新")
	r.Action = "incident." + v.Action
	if v.Note != "" {
		v.Note = Text(v.Note, 800)
	}
	switch v.Action {
	case "ticket":
		Check(i["linked"] == false, "事件已有工单关联请求")
		Check(!r.Exists("SELECT 1 FROM episodes WHERE incident_id=$1 AND since>$2", r.Resource, e["since"]), "请从最新轮次转单")
		r.Exec("UPDATE incidents SET linked=true WHERE id=$1", r.Resource)
		for _, prev := range r.Rows("SELECT * FROM episodes WHERE incident_id=$1 ORDER BY since", r.Resource) {
			handoff(r, i, prev, false)
			if prev["recovered_at"] != nil {
				handoff(r, i, prev, true)
			}
		}
		logStep(r, i, e, v.Action, "已提交工单请求")
		return M{"requested": true}
	case "ack", "claim", "assign":
		Check(e["recovered_at"] == nil, "本轮已恢复")
		h := Str(e, "handler")
		if v.Action == "claim" {
			Check(h == "" || h == r.Subject, "已由他人领取")
			h = r.Subject
		}
		if v.Action == "assign" {
			Permit(IsID(v.Handler) && len(r.Recipients(r.Item("rule", "respond", rule.ID), rule.Group, v.Handler)) == 1 && len(r.Recipients(r.Item("rule", "read", rule.ID), rule.Group, v.Handler)) == 1)
			h = v.Handler
		}
		e = r.One("UPDATE episodes SET handler=$1,ack_at=coalesce(ack_at,now()),revision=revision+1 WHERE id=$2 RETURNING *", h, v.Episode)
		if v.Action == "assign" {
			notify(r, rule, i, e, "assign")
		}
	case "recover":
		Check(e["recovered_at"] == nil, "本轮已恢复")
		return resolve(r, rule, i, e, Now(), Text(v.Note, 800))
	case "close":
		Check(e["recovered_at"] != nil && e["closed_at"] == nil, "需先核验恢复且尚未关闭")
		e = r.One("UPDATE episodes SET closed_at=clock_timestamp(),revision=revision+1 WHERE id=$1 RETURNING *", v.Episode)
	case "note":
		v.Note = Text(v.Note, 800)
	default:
		Fail(400, "transition", "不支持的动作")
	}
	logStep(r, i, e, v.Action, v.Note)
	return e
}
func retry(r *Request) any {
	i := r.One("SELECT * FROM incidents WHERE id=$1", r.Resource)
	id := Str(i, "rule_id")
	r.Joint(r.Item("rule", "respond", id), r.Item("rule", "read", id))
	r.RetryNotice(r.Resource, r.Param("notice"))
	return nil
}
