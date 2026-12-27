package automation

import (
	. "github.com/xuboboo/AIOps/backend/internal/automation/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"time"
)

func verifyPlan(r *Request, row M, all bool) Plan {
	plan := planOf(row)
	actor := As[Authority](row["authority"])
	auto := Str(row, "policy_id") != ""
	if auto {
		// Autonomous jobs carry a one-shot child delegation derived from a
		// two-person armed policy. There is no human reviewer on the job row;
		// platform liveJob still proves the child parent is armed, unexpired,
		// not revoked, tied to a live user session and to the exact item set.
		Check(row["reviewer"] == nil && row["approval"] == nil, "自主处置任务不应带人工审批")
		Check(row["expires_at"].(time.Time).After(Now()), "自主处置授权已过期")
		Permit(actor.Subject == row["actor"] && actor.Group == plan.Group && actor.Manifest.Job == row["id"] &&
			actor.Manifest.Version == row["digest"] && !actor.Manifest.Triggers && slices.Equal(actor.Manifest.Items, plan.items(r, "execute")))
		Check(r.Exists("SELECT 1 FROM remediation_policies WHERE id=$1 AND group_id=$2 AND template_id=$3", row["policy_id"], plan.Group, plan.Spec.Template), "自主处置策略不存在")
		r.Authorize(actor)
	} else {
		Check(row["reviewer"] != nil && row["actor"] != row["reviewer"] && row["expires_at"].(time.Time).After(Now()), "审批缺失或已过期")
		reviewer := As[Authority](row["approval"])
		Permit(actor.Subject == row["actor"] && reviewer.Subject == row["reviewer"] && actor.Group == plan.Group && reviewer.Group == plan.Group)
		Permit(actor.Manifest.Job == row["id"] && actor.Manifest.Version == row["digest"] && reviewer.Manifest.Version == row["digest"] &&
			reviewer.Manifest.Job == actor.Manifest.Job+"-approval" && slices.Equal(actor.Manifest.Items, plan.items(r, "execute")) && slices.Equal(reviewer.Manifest.Items, plan.items(r, "approve")))
		r.Authorize(actor)
		r.Authorize(reviewer)
	}
	_, digest := frozen(r, plan.Spec.Template, plan.Spec.Version)
	Check(digest == plan.Script, "版本不匹配")
	if all {
		if plan.Spec.Collection != "" {
			item := r.Item("collection", "use", plan.Spec.Collection)
			ticket := r.Ticket(actor, "asset", item)
			var response struct{ Valid bool }
			r.Do(r.S.Client, "POST", "https://asset:8080/internal/asset/v1/collections/verify", M{
				"delegation_id": actor.Delegation, "job_id": actor.Manifest.Job, "template_version": actor.Manifest.Version,
				"id": plan.Spec.Collection, "revision": plan.Revision, "members": plan.hostIDs()}, &response, ticket)
			Permit(response.Valid)
		}
		for _, t := range plan.Targets {
			t.Recheck(r, actor)
		}
	}
	return plan
}
func worker(r *Request, cl p.Claim, result bool) (M, p.Placement) {
	out := r.VerifyWorker(cl, "ops", result)
	row := load(r, cl.Job, true)
	a := As[Authority](row["authority"])
	Permit(row["request_id"] == cl.Request && row["node_id"] == cl.Node && a.Delegation == cl.Delegation && out.Capability == "ssh-inspection")
	r.Resource = cl.Job
	return row, out
}
func start(r *Request) any {
	var cl p.Claim
	input(r, &cl)
	row, _ := worker(r, cl, false)
	Check(row["state"] == "waiting", "作业已开始或已终止")
	plan := verifyPlan(r, row, true)
	out := Work{Program: plan.Program, Digest: plan.Script, Batch: plan.Spec.Batch, Timeout: plan.Spec.Timeout}
	for _, t := range plan.Targets {
		out.Targets = append(out.Targets, t.Host)
	}
	if !out.Valid() {
		block(r)
	}
	r.Exec("UPDATE jobs SET state='running',started_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$1", cl.Job)
	note(r, cl.Job, "running", "")
	return out
}
func step(r *Request) any {
	var cmd Report
	input(r, &cmd)
	row, _ := worker(r, cmd.Claim, false)
	Check(row["state"] == "running" && cmd.Value == nil && cmd.Error == "", "步骤状态无效")
	plan := verifyPlan(r, row, false)
	index := slices.Index(plan.hostIDs(), cmd.Server)
	Require(index >= 0 && cmd.Step > 0 && cmd.Step <= len(plan.Program.Steps()), "步骤不属于此任务")
	plan.Targets[index].Recheck(r, As[Authority](row["authority"]))
	Check(r.Exec(`UPDATE outcomes o SET state='running',started_at=clock_timestamp()
 WHERE job_id=$1 AND server_id=$2 AND step=$3 AND state='pending'
 AND NOT EXISTS(SELECT 1 FROM outcomes x WHERE x.job_id=o.job_id AND
 (x.batch<o.batch OR (x.server_id=o.server_id AND x.step<o.step)) AND x.state!='succeeded')`,
		cmd.Claim.Job, cmd.Server, cmd.Step) > 0, "步骤重复、乱序或前序未成功")
	return M{"allow": true}
}
func record(r *Request) any {
	var cmd Report
	input(r, &cmd)
	row, _ := worker(r, cmd.Claim, true)
	Check(OneOf(Str(row, "state"), "running", "cancelling"), "任务已结束")
	Require(Known(cmd.Error) && cmd.Duration >= 0 && cmd.Duration <= 90000, "结果或耗时不合法")
	state := "failed"
	var value, unit any
	plan := planOf(row)
	steps := plan.Program.Steps()
	Require(cmd.Step > 0 && cmd.Step <= len(steps), "步骤序号无效")
	expected := steps[cmd.Step-1]
	if cmd.Error == "" {
		v := cmd.Value
		checkValid := v != nil && v.Check == expected.Name && v.Value >= 0 && (v.Check == "space" && v.Value <= 100 && v.Unit == "%" ||
			v.Check == "uptime" && v.Value <= 3155760000 && v.Unit == "s" || v.Check == "health" && v.Value == 1 && v.Unit == "ok")
		actionValid := v != nil && expected.Action && v.Check == expected.Name && v.Value == 1 && v.Unit == "ok"
		Require(expected.Action && actionValid || !expected.Action && checkValid, "非预期检查结果")
		value, unit, state = v.Value, v.Unit, "succeeded"
	} else if OneOf(cmd.Error, "unknown", "timeout") {
		state = "unknown"
	}
	Check(r.Exec(`UPDATE outcomes SET state=$4,code=$5,value=$6,unit=$7,duration_ms=$8,ended_at=clock_timestamp()
   WHERE job_id=$1 AND server_id=$2 AND step=$3 AND state='running'`, cmd.Claim.Job, cmd.Server, cmd.Step, state, cmd.Error, value, unit, cmd.Duration) > 0, "步骤记录不匹配")
	return nil
}
func finish(r *Request) any {
	var cmd End
	input(r, &cmd)
	row, placement := worker(r, cmd.Claim, true)
	Require(Known(cmd.Reason), "未知失败原因")
	Check(OneOf(Str(row, "state"), "waiting", "running", "cancelling"), "原结果不可覆盖")
	id := cmd.Claim.Job
	summary := r.One(`SELECT count(*) total,count(*) FILTER(WHERE state='succeeded') ok,
 count(*) FILTER(WHERE state IN ('running','unknown')) uncertain FROM outcomes WHERE job_id=$1`, id)
	ok := summary["ok"].(int64)
	state := "failed"
	switch {
	case summary["uncertain"].(int64) > 0 || cmd.Reason == "unknown":
		state = "unknown"
	case ok > 0 && ok == summary["total"].(int64) && cmd.Reason == "":
		state = "succeeded"
	case row["state"] == "cancelling" || placement.State == "cancelling":
		state = "cancelled"
	case ok > 0:
		state = "partial"
	case OneOf(cmd.Reason, "authorization", "approval", "policy", "changed"):
		state = "denied"
	case cmd.Reason == "timeout":
		state = "timeout"
	}
	closeJob(r, row, state, cmd.Reason)
	return M{"state": state}
}
func closeJob(r *Request, row M, state, reason string) {
	id := Str(row, "id")
	r.Exec("UPDATE jobs SET state=$1,reason=$2,ended_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$3", state, reason, id)
	r.Exec("UPDATE outcomes SET state=CASE WHEN state='running' THEN 'unknown' ELSE 'skipped' END WHERE job_id=$1 AND state IN ('pending','running')", id)
	note(r, id, state, reason)
	result := "failed"
	if state == "succeeded" {
		result = "allowed"
	} else if state == "denied" {
		result = "denied"
	}
	r.Emit("audit", "job.result", id, M{"action": "job." + state, "resource": M{"type": "job", "id": id}, "result": result, "receipt": row["receipt"], "diff": M{}})
	settleJobOccupancy(r, row, state)
}
func reconcile(s *Server) {
	for s.Context().Err() == nil {
		select {
		case <-s.Context().Done():
			return
		case <-time.After(time.Second):
		}
		Background(func() {
			r := s.Background()
			if !s.Config.Ready(r) {
				return
			}
			r.Exec("DELETE FROM previews WHERE expires_at<now()")
			r.Exec("UPDATE jobs SET state='expired',ended_at=now(),reason='approval' WHERE state='pending' AND expires_at<now()")
			jobs := r.Rows(`SELECT id FROM jobs WHERE (state IN ('queued','waiting','running','cancelling') OR (ended_at IS NOT NULL AND NOT notified))
   ORDER BY updated_at LIMIT 12`)
			for _, j := range jobs {
				Background(func() { req := s.Background(); req.TX(func() any { syncJob(req, Str(j, "id")); return nil }) })
			}
			Background(func() {
				req := s.Background()
				req.TX(func() any { reconcileAutonomy(req); return nil })
			})
		})
	}
}
func syncJob(r *Request, id string) {
	rows := r.Rows("SELECT * FROM jobs WHERE id=$1 FOR UPDATE SKIP LOCKED", id)
	if len(rows) == 0 {
		return
	}
	row := rows[0]
	r.ID = Str(row, "request_id")
	state := Str(row, "state")
	if OneOf(state, "waiting", "running", "cancelling") && Str(row, "occupancy_id") != "" {
		occState, ok := renewJobOccupancy(r, id, Str(row, "occupancy_id"))
		if ok && (occState == "unknown" || occState == "released") {
			closeJob(r, row, "unknown", "occupancy_"+occState)
			return
		}
	}
	switch state {
	case "queued":
		// If the acknowledgment was lost, first reconcile against the durable
		// scheduler before re-checking. Its claim guard prevents a second run.
		var placement p.Placement
		var blocked bool
		var occupancyUnknown bool
		func() {
			defer func() {
				if v := recover(); v != nil {
					if ProblemFor(v).Status >= 500 {
						panic(v)
					}
					blocked = true
				}
			}()
			plan := verifyPlan(r, row, true)
			a := As[Authority](row["authority"])
			occ := acquireJobOccupancy(r, plan, id, a)
			if occ.ID != "" {
				r.Exec("UPDATE jobs SET occupancy_id=$1 WHERE id=$2", occ.ID, id)
				row["occupancy_id"] = occ.ID
			}
			if occ.State == "unknown" {
				occupancyUnknown = true
				return
			}
			placement = r.Dispatch(a, plan.hostIDs(), plan.Targets[0].Host.Region, "ops", "ssh-inspection", "")
		}()
		if occupancyUnknown {
			closeJob(r, row, "unknown", "occupancy_unknown")
			return
		}
		if blocked {
			closeJob(r, row, "denied", "authorization_or_node")
			return
		}
		r.Exec("UPDATE jobs SET node_id=$2,state='waiting',updated_at=clock_timestamp() WHERE id=$1", id, placement.Node)
		note(r, id, "waiting", "")
	case "waiting", "running", "cancelling":
		status := r.StatusOf(id, false)
		switch status.State {
		case "waiting", "running", "cancelling":
			r.Exec("UPDATE jobs SET updated_at=clock_timestamp() WHERE id=$1", id)
		case "denied", "cancelled":
			closeJob(r, row, status.State, "authorization_or_node")
		default:
			closeJob(r, row, "unknown", "lost_result")
		}
	default:
		if row["notified"] == true || row["ended_at"] == nil {
			return
		}
		plan := planOf(row)
		r.Notify(id, NewID(), p.Audience{Item: r.Item("group", "jobs", plan.Group), Group: plan.Group, Subject: Str(row, "actor")}, plan.Spec.Channels, "JOB-"+id[:8], state, "/automation/jobs?id="+id)
		r.Exec("UPDATE jobs SET notified=true WHERE id=$1", id)
	}
}
