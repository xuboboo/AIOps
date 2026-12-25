package bastion

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"time"
)

type window struct {
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	Operations []string  `json:"operations"`
}

func ts(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }
func (w *window) check(from, to time.Time, max []string) {
	w.Start = ts(w.Start)
	w.End = ts(w.End)
	Require(!w.Start.Before(from) && !w.End.After(to) && w.End.After(w.Start) && w.End.After(Now()) &&
		w.End.Sub(w.Start) <= 24*time.Hour && subset(w.Operations, max), "授权时段与操作不能超出原申请或策略范围")
}
func linked(r *Request, g, ticket, incident string, needed bool) {
	Require(!needed || IsID(ticket), "策略要求关联工单")
	if ticket != "" {
		Require(IsID(ticket), "工单编号无效")
		var info M
		r.Read("itsm", "/tickets/"+ticket, &info)
		Permit(info["application_group"] == g || info["handling_group"] == g)
		Check(!OneOf(Str(info, "status"), "closed", "withdrawn", "cancelled"), "关联工单已结束")
	}
	if incident != "" {
		Require(IsID(incident), "事件编号无效")
		var info M
		r.Read("alert", "/incidents/"+incident, &info)
		Permit(info["group_id"] == g)
	}
}
func reviewLog(r *Request, id string, n int, state, reason string) {
	r.Exec("INSERT INTO reviews(application_id,revision,state,actor,remarks,request_id) VALUES($1,$2,$3,$4,$5,$6)", id, n, state, r.Subject, reason, r.ID)
}
func apply(r *Request) any {
	var in struct {
		window
		Policy   string `json:"policy_id"`
		Reason   string
		Ticket   string `json:"ticket_id"`
		Incident string `json:"incident_id"`
	}
	r.Bind(&in)
	rec := r.Fetch("policy", in.Policy, true)
	v := As[Policy](rec.Data)
	in.check(v.Starts, v.Ends, v.Operations)
	require(r, rec.Group, v.items(r, rec.ID, append(slices.Clone(in.Operations), "apply")...)...)
	Check(rec.State == "active", "策略已停用")
	host, _ := v.source(r)
	Permit(host.Group == rec.Group)
	linked(r, rec.Group, in.Ticket, in.Incident, v.Ticket)
	id := NewID()
	r.Resource = id
	r.Exec(`INSERT INTO applications(id,policy_id,policy_revision,actor,group_id,server_id,account_id,reason,ticket_id,incident_id,requested_from,requested_to,operations,request_id,state)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8,nullif($9,''),nullif($10,''),$11,$12,$13,$14,'pending')`,
		id, rec.ID, rec.Revision, r.Subject, rec.Group, v.Server, v.Account, Text(in.Reason, 240), in.Ticket, in.Incident, in.Start, in.End, in.Operations, r.ID)
	reviewLog(r, id, 1, "pending", in.Reason)
	r.Status = 201
	return M{"id": id, "state": "pending", "revision": 1}
}
func applications(r *Request) any {
	rows := r.Rows(`SELECT a.*,p.name policy,p.data->>'mode' AS mode,coalesce(a.valid_to,a.requested_to)<now() AS expired
  FROM applications a JOIN records p ON p.id=a.policy_id WHERE ($1='' OR a.state=$1) AND ($2='' OR a.server_id=$2) ORDER BY a.created_at DESC`, r.Query("state"), r.Query("server"))
	// What an application needs depends on whether the caller is its applicant.
	type entry struct {
		policy                     Policy
		group, policyID, operation string
	}
	entries := make([]entry, len(rows))
	for i, a := range rows {
		entries[i] = entry{Policy{Server: Str(a, "server_id"), Account: Str(a, "account_id")}, Str(a, "group_id"), Str(a, "policy_id"), "approve"}
		if a["actor"] == r.Subject {
			entries[i].operation = "apply"
		}
	}
	ok := listing(r, entries, func(e entry) string { return e.group }, func(e entry) []p.Item {
		return e.policy.items(r, e.policyID, e.operation)
	})
	// The review history of every shown application is read in one query.
	ids, history := []string{}, map[string][]M{}
	for i, a := range rows {
		if ok[i] {
			id := Str(a, "id")
			ids, history[id] = append(ids, id), []M{}
		}
	}
	for _, step := range r.Rows("SELECT application_id,revision,actor,state,remarks,at FROM reviews WHERE application_id=ANY($1::text[]) ORDER BY at", ids) {
		id := Str(step, "application_id")
		delete(step, "application_id")
		history[id] = append(history[id], step)
	}
	out := []M{}
	for i, a := range rows {
		if !ok[i] {
			continue
		}
		delete(a, "review_grant")
		a["history"] = history[Str(a, "id")]
		out = append(out, a)
	}
	return r.List(out)
}
func requestRow(r *Request, id string, lock bool) M {
	q := "SELECT * FROM applications WHERE id=$1"
	if lock {
		q += " FOR UPDATE"
	}
	return r.One(q, id)
}
func policyFor(r *Request, a M) (Record, Policy) {
	rec := r.Fetch("policy", Str(a, "policy_id"), false)
	v := As[Policy](rec.Data)
	Check(rec.State == "active" && rec.Group == a["group_id"] && int32(rec.Revision) == a["policy_revision"] &&
		v.Server == a["server_id"] && v.Account == a["account_id"], "策略已停用或变更，请重新申请")
	return rec, v
}
func supplement(r *Request) any {
	var in struct {
		Reason   string
		Revision int
	}
	r.Bind(&in)
	a := requestRow(r, r.Resource, true)
	rec, v := policyFor(r, a)
	Permit(a["actor"] == r.Subject)
	require(r, rec.Group, v.items(r, rec.ID, "apply")...)
	Check(a["state"] == "more" && a["revision"] == int32(in.Revision) && a["requested_to"].(time.Time).After(Now()), "申请不可补充")
	r.Exec("UPDATE applications SET reason=$1,state='pending',revision=revision+1 WHERE id=$2", Text(in.Reason, 240), r.Resource)
	reviewLog(r, r.Resource, in.Revision+1, "pending", in.Reason)
	return M{"state": "pending", "revision": in.Revision + 1}
}
func scopeHash(a M, w window) string {
	return Digest(JSON(M{"application_id": a["id"], "policy_id": a["policy_id"], "revision": a["policy_revision"], "server": a["server_id"],
		"account": a["account_id"], "user": a["actor"], "group": a["group_id"], "start": ts(w.Start), "end": ts(w.End), "operations": w.Operations,
		"ticket": a["ticket_id"], "incident": a["incident_id"], "reason": a["reason"]}))
}
func review(r *Request) any {
	var in struct {
		window
		State, Remarks string
		Revision       int
	}
	r.Bind(&in)
	a := requestRow(r, r.Resource, true)
	rec, v := policyFor(r, a)
	Permit(a["actor"] != r.Subject)
	items := v.items(r, rec.ID, "approve")
	require(r, rec.Group, items...)
	Check(a["state"] == "pending" && a["revision"] == int32(in.Revision), "申请状态或版本已经变化")
	Require(OneOf(in.State, "approved", "rejected", "more"), "请选择审批结果")
	note := Text(in.Remarks, 240)
	var from, to, grant, ops, digest any
	if in.State == "approved" {
		in.check(a["requested_from"].(time.Time), a["requested_to"].(time.Time), Strings(a, "operations"))
		Check(in.End.Before(Now().Add(24*time.Hour)), "生效截止时间须在未来 24 小时内")
		sum := scopeHash(a, in.window)
		from, to, ops, digest = in.Start, in.End, in.Operations, sum
		grant = r.Delegate(p.Manifest{Job: r.Resource + "-approval", Version: sum, Items: items, TTL: 86400}, rec.Group)
	}
	r.Exec(`UPDATE applications SET state=$1,remarks=$2,reviewed_at=now(),reviewer=$3,valid_from=$4,valid_to=$5,
 allowed=$6,review_grant=$7,digest=$8,revision=revision+1 WHERE id=$9`, in.State, note, r.Subject, from, to, ops, grant, digest, r.Resource)
	reviewLog(r, r.Resource, in.Revision+1, in.State, note)
	return M{"state": in.State, "revision": in.Revision + 1}
}
func revoke(r *Request) any {
	var in struct{ Reason string }
	r.Bind(&in)
	a := requestRow(r, r.Resource, true)
	rec, v := policyFor(r, a)
	op := "approve"
	if a["actor"] == r.Subject {
		op = "apply"
	}
	require(r, rec.Group, v.items(r, rec.ID, op)...)
	Check(OneOf(Str(a, "state"), "approved", "pending", "more", "consumed"), "审批已结束")
	r.Exec("UPDATE applications SET state='revoked',terminated_by=$2,terminated_at=now(),revision=revision+1 WHERE id=$1", r.Resource, r.Subject)
	r.Exec("UPDATE sessions SET terminated_at=now(),terminated_by=$2,reason='revoked' WHERE application_id=$1 AND ended_at IS NULL", r.Resource, r.Subject)
	reviewLog(r, r.Resource, int(a["revision"].(int32))+1, "revoked", Text(in.Reason, 160))
	return M{"state": "revoked"}
}
func verified(r *Request, a M, state string) (Record, Policy) {
	rec, v := policyFor(r, a)
	Check(a["state"] == state && a["actor"] != a["reviewer"], "当前申请不可用")
	w := window{a["valid_from"].(time.Time), a["valid_to"].(time.Time), Strings(a, "allowed")}
	Check(scopeHash(a, w) == a["digest"] && !Now().Before(w.Start) && Now().Before(w.End), "授权未生效、已过期或范围变更")
	reviewer := As[Authority](a["review_grant"])
	Permit(reviewer.Subject == a["reviewer"] && reviewer.Manifest.Version == a["digest"] && reviewer.Group == rec.Group &&
		reviewer.Manifest.Job == Str(a, "id")+"-approval" && slices.Equal(reviewer.Manifest.Items, v.items(r, rec.ID, "approve")))
	r.Authorize(reviewer)
	return rec, v
}
