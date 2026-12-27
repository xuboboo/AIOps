package automation

import (
	. "github.com/xuboboo/AIOps/backend/internal/automation/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	"github.com/xuboboo/AIOps/backend/pkg/targetv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"time"
)

type Selection struct {
	Server  string `json:"server_id"`
	Account string `json:"account_id"`
}
type Spec struct {
	Template   string      `json:"template_id"`
	Version    int         `json:"version"`
	Targets    []Selection `json:"targets"`
	Collection string      `json:"collection_id"`
	Batch      int         `json:"batch_size"`
	Timeout    int         `json:"timeout_seconds"`
	Purpose    string      `json:"purpose"`
	Channels   []string    `json:"channels"`
}
type Plan struct {
	Spec     Spec              `json:"parameters"`
	Group    string            `json:"group_id"`
	Name     string            `json:"name"`
	Revision int               `json:"collection_revision"`
	Risk     string            `json:"risk"`
	Script   string            `json:"script_digest"`
	Program  Program           `json:"program"`
	Targets  []targetv1.Target `json:"targets"`
}

func (v Plan) hostIDs() []string {
	ids := []string{}
	for _, t := range v.Targets {
		ids = append(ids, t.Host.Server)
	}
	return ids
}
func (v Plan) items(r *Request, action string) []p.Item {
	items := []p.Item{r.Item("template", action, v.Spec.Template)}
	if action == "execute" {
		items = append(items, r.Item("group", "run", v.Group))
		if v.Spec.Collection != "" {
			items = append(items, r.Item("collection", "use", v.Spec.Collection))
		}
	}
	for _, t := range v.Targets {
		if action == "execute" {
			items = append(items, t.Items(r.S.Name)...)
		} else {
			items = append(items, r.Item("server", action, t.Host.Server), r.Item("account", action, t.Host.Account))
		}
	}
	return items
}
func build(r *Request, s Spec) Plan {
	Require(len(s.Targets) > 0 && len(s.Targets) <= 16 && s.Batch >= 1 && s.Batch <= 5 && s.Timeout >= 2 && s.Timeout <= 45, "目标 1–16 台，每批 1–5 台，步骤超时 2–45 秒")
	Require(OneOf(s.Purpose, "inspection", "diagnosis", "verification", "remediation") && len(s.Channels) <= 5, "请选择标准用途及通知渠道")
	for _, v := range s.Channels {
		Require(v == "inbox" || IsID(v), "无效通知渠道")
	}
	v := r.Get("template", s.Template, "read")
	program, digest := frozen(r, s.Template, s.Version)
	if len(program.Actions) > 0 {
		Require(s.Purpose == "remediation", "含处置动作的模板只能用于自主处置")
	} else {
		Require(s.Purpose != "remediation", "自主处置必须选择含白名单动作的已审核模板")
	}
	plan := Plan{Spec: s, Group: v.Group, Name: v.Name, Program: program, Script: digest, Risk: program.Risk}
	if len(s.Targets) > 5 {
		plan.Risk = "L2"
	}
	accounts := map[string]string{}
	plan.Spec.Targets = nil
	for _, entry := range s.Targets {
		Require(IsID(entry.Server) && IsID(entry.Account), "请选择已登记的测试目标和执行账号")
		if existing, ok := accounts[entry.Server]; ok {
			Check(existing == entry.Account, "同一目标不能选用两个账号")
			continue
		}
		accounts[entry.Server] = entry.Account
		plan.Spec.Targets = append(plan.Spec.Targets, entry)
		plan.Targets = append(plan.Targets, targetv1.Target{Host: p.SSHEndpoint{Server: entry.Server, Account: entry.Account}})
	}
	groupActions(r, v.Group, plan.items(r, "execute")...)
	if s.Collection != "" {
		Require(IsID(s.Collection), "集合编号无效")
		var col Record
		r.Read("asset", "/collections/"+s.Collection, &col)
		members := Strings(col.Data, "members")
		ids := plan.hostIDs()
		slices.Sort(ids)
		slices.Sort(members)
		Check(col.Group == v.Group && col.State == "active" && slices.Equal(members, ids), "请确认集合中每个目标及其适用账号，范围已变化时需重新选择")
		plan.Revision = col.Revision
	}
	for i, entry := range plan.Spec.Targets {
		t := targetv1.Resolve(r, entry.Server, entry.Account, v.Group)
		plan.Targets[i] = t
		Check(plan.Targets[0].Host.Region == t.Host.Region, "请按区域分开提交")
	}
	return plan
}
func preview(r *Request) any {
	var s Spec
	input(r, &s)
	plan := build(r, s)
	sum := Digest(JSON(plan))
	entry := r.One("INSERT INTO previews(subject,input,digest) VALUES($1,$2,$3) RETURNING id,expires_at", r.Subject, s, sum)
	return M{"id": entry["id"], "expires_at": entry["expires_at"], "digest": sum, "plan": plan, "requires_approval": true}
}
func note(r *Request, id, state, reason string) {
	r.Exec("INSERT INTO job_events(job_id,actor,request_id,state,note) VALUES($1,$2,$3,$4,$5)", id, r.Subject, r.ID, state, reason)
}
func submit(r *Request) any {
	var in struct {
		Preview string
		Digest  string
	}
	input(r, &in)
	row := r.One("SELECT * FROM previews WHERE id=$1 AND subject=$2 AND used_at IS NULL AND expires_at>now() FOR UPDATE", in.Preview, r.Subject)
	plan := build(r, As[Spec](row["input"]))
	digest := Digest(JSON(plan))
	Check(digest == in.Digest && row["digest"] == digest, "目标、版本或执行身份变化，需重新预览")
	id := NewID()
	authority := r.Delegate(p.Manifest{Job: id, Version: digest, Items: plan.items(r, "execute"), TTL: 3600}, plan.Group)
	r.Exec("UPDATE previews SET used_at=now() WHERE id=$1", in.Preview)
	r.Exec(`INSERT INTO jobs(id,template_id,version,group_id,actor,request_id,receipt,authority,snapshot,digest)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, id, plan.Spec.Template, plan.Spec.Version, plan.Group, r.Subject, r.ID, r.Identity.Receipt, authority, plan, digest)
	for i, target := range plan.Targets {
		for n, step := range plan.Program.Steps() {
			r.Exec("INSERT INTO outcomes(job_id,server_id,step,batch,check_name) VALUES($1,$2,$3,$4,$5)", id, target.Host.Server, n+1, 1+i/plan.Spec.Batch, step.Name)
		}
	}
	note(r, id, "pending", "")
	r.Resource = id
	r.Status = 201
	return M{"id": id, "state": "pending", "digest": digest, "request_id": r.ID}
}
func load(r *Request, id string, lock bool) M {
	q := "SELECT * FROM jobs WHERE id=$1"
	if lock {
		q += " FOR UPDATE"
	}
	return r.One(q, id)
}
func planOf(row M) Plan {
	v := As[Plan](row["snapshot"])
	Check(Digest(JSON(v)) == row["digest"] && v.Spec.Template == row["template_id"] && v.Group == row["group_id"], "作业快照异常")
	return v
}
func visibleJob(r *Request, row M) bool {
	v := planOf(row)
	items := append(v.items(r, "read"), r.Item("group", "jobs", v.Group))
	for _, d := range r.Batch(items) {
		if !d.Allow || !slices.Contains(d.Groups, v.Group) {
			return false
		}
	}
	return true
}
func public(row M) M {
	for _, k := range []string{"authority", "approval", "receipt", "notified"} {
		delete(row, k)
	}
	return row
}
func listJobs(r *Request) any {
	rows := r.Rows(`SELECT jobs.*,
 EXISTS(SELECT 1 FROM outcomes o WHERE o.job_id=jobs.id AND o.state='succeeded'
 AND ((check_name='space' AND value>=80) OR (check_name='uptime' AND value<300))) AS finding
 FROM jobs WHERE ($1='' OR state=$1) AND ($2='' OR group_id=$2)
 AND ($3='' OR template_id=$3) AND ($4='' OR strpos(lower(snapshot->>'name'),lower($4))>0 OR request_id=$4)
 ORDER BY created_at DESC`, r.Query("state"), r.Query("group"), r.Query("template"), r.Query("q"))
	out := []M{}
	for _, row := range rows {
		if visibleJob(r, row) {
			out = append(out, public(row))
		}
	}
	return r.List(out)
}
func detail(r *Request) any {
	row := load(r, r.Resource, false)
	Visible(visibleJob(r, row))
	row["steps"] = r.Rows("SELECT * FROM outcomes WHERE job_id=$1 ORDER BY batch,server_id,step", r.Resource)
	compare(r, row, row["steps"].([]M))
	row["events"] = r.Rows("SELECT * FROM job_events WHERE job_id=$1 ORDER BY at", r.Resource)
	row["notices"] = r.Notices(r.Resource)
	return public(row)
}

// Preserve the full job visibility rules, but expose only aggregate outcomes.
func jobSummary(r *Request) any {
	row := load(r, r.Resource, false)
	Visible(visibleJob(r, row))
	state := Str(row, "state")
	Check(OneOf(state, "succeeded", "failed", "timeout", "partial", "denied", "unknown") && row["ended_at"] != nil, "请等待作业结束后再分析")
	category := "execution"
	switch Str(row, "reason") {
	case "authorization", "approval", "changed", "account":
		category = "permission"
	case "policy", "host_identity":
		category = "policy"
	case "connection":
		category = "environment"
	case "check_failed", "invalid_result":
		category = "check"
	}
	if state == "succeeded" {
		category = "completed"
	}
	if state == "unknown" || state == "timeout" {
		category = "uncertain"
	}
	out := r.One(`SELECT count(*) AS total,count(*) FILTER(WHERE state='succeeded') AS passed
 FROM outcomes WHERE job_id=$1`, r.Resource)
	return M{"id": r.Resource, "group_id": row["group_id"], "version": row["version"], "ended_at": row["ended_at"],
		"state": state, "phase": planOf(row).Spec.Purpose, "category": category, "total": out["total"], "passed": out["passed"]}
}
func approve(r *Request) any {
	var in struct {
		Digest string
		Accept bool
	}
	input(r, &in)
	row := load(r, r.Resource, true)
	Visible(visibleJob(r, row))
	plan := planOf(row)
	items := plan.items(r, "approve")
	groupActions(r, plan.Group, items...)
	Permit(row["actor"] != r.Subject)
	Check(row["state"] == "pending" && in.Digest == row["digest"] && row["expires_at"].(time.Time).After(Now()), "任务或快照已变更")
	state := "rejected"
	var authority *Authority
	if in.Accept {
		fresh := buildForApproval(r, plan)
		Check(fresh == in.Digest, "目标已改变，请重新提交")
		a := r.Delegate(p.Manifest{Job: r.Resource + "-approval", Version: in.Digest, Items: items, TTL: 3600}, plan.Group)
		authority = &a
		state = "queued"
	}
	r.Exec(`UPDATE jobs SET reviewer=$1,reviewed_at=clock_timestamp(),approval=$2,state=$3,review_request=$4,
   ended_at=CASE WHEN $3='rejected' THEN now() END,updated_at=now() WHERE id=$5`, r.Subject, authority, state, r.ID, r.Resource)
	if !in.Accept {
		r.Exec("UPDATE outcomes SET state='skipped' WHERE job_id=$1", r.Resource)
	}
	note(r, r.Resource, state, "")
	return M{"state": state}
}
func buildForApproval(r *Request, plan Plan) string {
	prog, hash := frozen(r, plan.Spec.Template, plan.Spec.Version)
	plan.Program, plan.Script = prog, hash
	// An approver does not acquire an operator's SSH permissions. Re-evaluation
	// under the submitter's full delegation is mandatory before dispatch.
	return Digest(JSON(plan))
}
func cancel(r *Request) any {
	row := load(r, r.Resource, true)
	Visible(visibleJob(r, row))
	action := "cancel"
	if r.Subject != row["actor"] {
		action = "supervise"
	}
	group := Str(row, "group_id")
	groupActions(r, group, r.Item("group", action, group))
	state := Str(row, "state")
	Check(OneOf(state, "pending", "queued", "waiting", "running"), "本次任务不能取消")
	next := "cancelled"
	if state == "waiting" || state == "running" {
		result := r.StatusOf(r.Resource, true)
		if result.State != "cancelled" {
			next = "cancelling"
		}
	}
	if next == "cancelled" {
		r.Exec("UPDATE outcomes SET state='skipped' WHERE job_id=$1 AND state='pending'", r.Resource)
	}
	r.Exec(`UPDATE jobs SET state=$1,cancelled_at=clock_timestamp(),cancelled_by=$2,updated_at=now(),
  ended_at=CASE WHEN $1='cancelled' THEN now() END WHERE id=$3`, next, r.Subject, r.Resource)
	note(r, r.Resource, next, "")
	return M{"state": next}
}
