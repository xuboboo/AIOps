package automation

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	. "github.com/xuboboo/AIOps/backend/internal/automation/protocol"
	"github.com/xuboboo/AIOps/backend/pkg/controlledssh"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

// Autonomous remediation v1.
//
// A policy is created by an operator (automation.group.remediate) and must be
// armed by a different reviewer (automation.group.arm). Arming creates a
// short-lived (5 min .. 24 h) standing platform delegation tied to the arming
// user's live session and the frozen plan (template + exact targets + items).
// An alert event from T05 may then derive a one-shot child delegation for one
// concrete job. No policy can exceed the reviewed template's finite vocabulary:
// one allowlisted action followed by mandatory post-verification checks.

var (
	autonomyRuleRE = regexp.MustCompile(`^[a-zA-Z0-9_./:-]{1,96}$`)
	severityLevels = []string{"info", "warning", "error", "critical"}
)

type policyInput struct {
	Name             string
	Description      string
	Group            string `json:"group_id"`
	Template         string `json:"template_id"`
	Version          int    `json:"version"`
	Targets          []Selection
	MatchEnvironment string `json:"match_environment"`
	MatchRule        string `json:"match_rule"`
	MatchMetric      string `json:"match_metric"`
	MatchSeverity    string `json:"match_severity"`
	Priority         int
	ArmSeconds       int `json:"arm_seconds"`
	CooldownSeconds  int `json:"cooldown_seconds"`
	MaxPerHour       int `json:"max_per_hour"`
	BatchSize        int `json:"batch_size"`
	TimeoutSeconds   int `json:"timeout_seconds"`
	Channels         []string
	Revision         int
}

func normalizePolicy(in *policyInput) {
	if in.Name == "" {
		in.Name = "自主处置策略"
	}
	if in.Channels == nil {
		in.Channels = []string{"inbox"}
	}
	if in.ArmSeconds == 0 {
		in.ArmSeconds = 3600
	}
	if in.MaxPerHour == 0 {
		in.MaxPerHour = 1
	}
	if in.BatchSize == 0 {
		in.BatchSize = 1
	}
	if in.TimeoutSeconds == 0 {
		in.TimeoutSeconds = 20
	}
}

func policySpec(in policyInput) Spec {
	return Spec{Template: in.Template, Version: in.Version, Targets: in.Targets, Batch: in.BatchSize,
		Timeout: in.TimeoutSeconds, Purpose: "remediation", Channels: in.Channels}
}

func validatePolicyInput(in *policyInput) {
	in.Name = Text(in.Name, 120)
	in.Description = strings.TrimSpace(in.Description)
	if in.Description != "" {
		in.Description = Paragraph(in.Description, 1000)
	}
	Require(IsID(in.Group) && IsID(in.Template) && len(in.Targets) >= 1 && len(in.Targets) <= 8, "策略名称、组、模板或目标无效")
	Require(in.Version >= 1 && in.Priority >= 0 && in.Priority <= 100, "模板版本或优先级无效")
	Require(in.ArmSeconds >= 300 && in.ArmSeconds <= 86400, "武装有效期需为 300 到 86400 秒")
	Require(in.CooldownSeconds >= 0 && in.CooldownSeconds <= 86400, "冷却时间无效")
	Require(in.MaxPerHour >= 1 && in.MaxPerHour <= 10, "每小时最多执行次数需为 1 到 10")
	Require(in.BatchSize >= 1 && in.BatchSize <= 5 && in.TimeoutSeconds >= 2 && in.TimeoutSeconds <= 45, "批量或超时无效")
	in.MatchEnvironment = strings.TrimSpace(in.MatchEnvironment)
	if in.MatchEnvironment != "" {
		in.MatchEnvironment = Text(in.MatchEnvironment, 48)
	}
	in.MatchRule = strings.TrimSpace(in.MatchRule)
	in.MatchMetric = strings.TrimSpace(in.MatchMetric)
	in.MatchSeverity = strings.TrimSpace(in.MatchSeverity)
	Require(in.MatchRule == "" || autonomyRuleRE.MatchString(in.MatchRule) && !strings.Contains(in.MatchRule, ".."), "匹配规则 ID 无效")
	Require(in.MatchMetric == "" || autonomyRuleRE.MatchString(in.MatchMetric) && !strings.Contains(in.MatchMetric, ".."), "匹配指标无效")
	Require(in.MatchSeverity == "" || slices.Contains(severityLevels, in.MatchSeverity), "匹配级别无效")
}

// groupAllowed reports whether the current user has at least one of the named
// group actions on this exact group. Group-scoped permissions are the existing
// T03 model (automation.group.run/jobs/...); this helper keeps list filtering
// from panicking on the first non-matching group.
func groupAllowed(r *Request, group string, actions ...string) bool {
	if !IsID(group) || len(actions) == 0 {
		return false
	}
	items := make([]p.Item, 0, len(actions))
	for _, action := range actions {
		items = append(items, r.Item("group", action, group))
	}
	for _, d := range r.Batch(items) {
		if d.Allow && slices.Contains(d.Groups, group) {
			return true
		}
	}
	return false
}

func intField(data M, key string, fallback int) int {
	switch v := data[key].(type) {
	case int:
		return v
	case int32:
		return int(v)
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return fallback
	}
}

func actionViews(actions []controlledssh.Action) []M {
	out := make([]M, 0, len(actions))
	for _, a := range actions {
		label := "白名单动作"
		if a.Kind == "restart-service" {
			label = "重启服务 " + a.Service
		}
		out = append(out, M{"kind": a.Kind, "service": a.Service, "label": label})
	}
	return out
}

func planSummary(plan Plan) M {
	targets := []M{}
	for _, t := range plan.Targets {
		targets = append(targets, M{"server_id": t.Host.Server, "account_id": t.Host.Account})
	}
	return M{"name": plan.Name, "risk": plan.Program.Risk, "engine": plan.Program.Engine,
		"checks": plan.Program.Checks, "actions": actionViews(plan.Program.Actions), "targets": targets}
}

func policyView(row M) M {
	plan := As[Plan](row["plan"])
	view := M{
		"id": row["id"], "name": row["name"], "description": row["description"], "group_id": row["group_id"],
		"state": row["state"], "creator": row["creator"], "armed_by": row["armed_by"], "armed_at": row["armed_at"],
		"expires_at": row["expires_at"], "arm_seconds": row["arm_seconds"], "created_at": row["created_at"],
		"updated_at": row["updated_at"], "revision": row["revision"],
		"match_environment": row["match_environment"], "match_rule": row["match_rule"],
		"match_metric": row["match_metric"], "match_severity": row["match_severity"], "priority": row["priority"],
		"template_id": row["template_id"], "template_version": row["template_version"], "template_name": plan.Name,
		"risk": plan.Program.Risk, "engine": plan.Program.Engine, "checks": plan.Program.Checks,
		"actions": actionViews(plan.Program.Actions), "targets": row["targets"],
		"batch_size": row["batch_size"], "timeout_seconds": row["timeout_seconds"],
		"cooldown_seconds": row["cooldown_seconds"], "max_per_hour": row["max_per_hour"], "channels": row["channels"],
	}
	return view
}

func listPolicies(r *Request) any {
	rows := r.Rows(`SELECT * FROM remediation_policies ORDER BY priority DESC, created_at DESC, id`)
	items := []M{}
	for _, row := range rows {
		if q := r.Query("group"); q != "" && row["group_id"] != q {
			continue
		}
		if s := r.Query("state"); s != "" && row["state"] != s {
			continue
		}
		if q := strings.ToLower(strings.TrimSpace(r.Query("q"))); q != "" && !strings.Contains(strings.ToLower(Str(row, "name")+" "+Str(row, "description")), q) {
			continue
		}
		if !groupAllowed(r, Str(row, "group_id"), "remediate", "arm", "jobs") {
			continue
		}
		items = append(items, policyView(row))
	}
	return r.List(items)
}

func policyDetail(r *Request) any {
	row := r.One("SELECT * FROM remediation_policies WHERE id=$1", r.Resource)
	Visible(groupAllowed(r, Str(row, "group_id"), "remediate", "arm", "jobs"))
	return policyView(row)
}

func createPolicy(r *Request) any {
	var in policyInput
	r.Bind(&in)
	Require(IsID(in.Group), "请选择工作组")
	if !groupAllowed(r, in.Group, "remediate") {
		groupActions(r, in.Group, r.Item("group", "remediate", in.Group))
	}
	normalizePolicy(&in)
	validatePolicyInput(&in)
	plan := build(r, policySpec(in))
	Require(len(plan.Program.Actions) == 1, "自主处置策略必须引用含白名单动作的已审核模板")
	Require(len(plan.Program.Checks) > 0, "自主处置策略缺少后置验证检查")
	id := NewID()
	r.Exec(`INSERT INTO remediation_policies(id,name,description,group_id,state,creator,arm_seconds,
 match_environment,match_rule,match_metric,match_severity,priority,template_id,template_version,targets,batch_size,timeout_seconds,channels,
 cooldown_seconds,max_per_hour,plan)
 VALUES($1,$2,$3,$4,'pending',$5,$6,$7,$8,$9,$10,$11,$12,$13,$14::jsonb,$15,$16,$17,$18,$19,$20::jsonb)`,
		id, in.Name, in.Description, in.Group, r.Subject, in.ArmSeconds, in.MatchEnvironment, in.MatchRule, in.MatchMetric, in.MatchSeverity, in.Priority,
		in.Template, in.Version, string(JSON(in.Targets)), in.BatchSize, in.TimeoutSeconds, in.Channels, in.CooldownSeconds, in.MaxPerHour, string(JSON(plan)))
	r.Resource = id
	r.Status = 201
	r.Diff = M{"state": "pending", "actions": 1, "targets": len(plan.Targets)}
	return policyView(r.One("SELECT * FROM remediation_policies WHERE id=$1", id))
}

func editPolicy(r *Request) any {
	var in policyInput
	r.Bind(&in)
	row := r.One("SELECT * FROM remediation_policies WHERE id=$1 FOR UPDATE", r.Resource)
	group := Str(row, "group_id")
	if !groupAllowed(r, group, "remediate") {
		groupActions(r, group, r.Item("group", "remediate", group))
	}
	Require(in.Group == "" || in.Group == group, "策略归属组不可变更")
	in.Group = group
	Check(in.Revision == intField(row, "revision", 1), "策略已变化，请刷新")
	Check(Str(row, "state") != "armed", "策略已武装，请先暂停再编辑")
	normalizePolicy(&in)
	// Editing retains creator identity so the two-person arming rule continues
	// to bind the original author, regardless of who edits later.
	validatePolicyInput(&in)
	plan := build(r, policySpec(in))
	Require(len(plan.Program.Actions) == 1, "自主处置策略必须引用含白名单动作的已审核模板")
	r.Exec(`UPDATE remediation_policies SET name=$1,description=$2,match_environment=$3,match_rule=$4,match_metric=$5,
 match_severity=$6,priority=$7,template_id=$8,template_version=$9,targets=$10::jsonb,batch_size=$11,timeout_seconds=$12,channels=$13,
 arm_seconds=$14,cooldown_seconds=$15,max_per_hour=$16,plan=$17::jsonb,state='pending',armed_by=NULL,armed_at=NULL,expires_at=NULL,authority=NULL,
 updated_at=clock_timestamp(),revision=revision+1 WHERE id=$18 AND revision=$19`,
		in.Name, in.Description, in.MatchEnvironment, in.MatchRule, in.MatchMetric, in.MatchSeverity, in.Priority, in.Template, in.Version,
		string(JSON(in.Targets)), in.BatchSize, in.TimeoutSeconds, in.Channels, in.ArmSeconds, in.CooldownSeconds, in.MaxPerHour, string(JSON(plan)),
		r.Resource, in.Revision)
	r.Diff = M{"state": "pending", "revision": in.Revision + 1}
	return policyView(r.One("SELECT * FROM remediation_policies WHERE id=$1", r.Resource))
}

func revokePolicyDelegation(r *Request, raw any) {
	if raw == nil {
		return
	}
	a := As[Authority](raw)
	if a.Delegation == "" || !IsID(a.Delegation) {
		return
	}
	func() {
		defer func() {
			if v := recover(); v != nil {
				_ = ProblemFor(v) // disarm must never leave the policy stuck armed on a stale delegation
			}
		}()
		r.System("delegations/"+a.Delegation+"/revoke", M{}, nil)
	}()
}

func armPolicy(r *Request) any {
	var in struct {
		Revision   int `json:"revision"`
		ArmSeconds int `json:"arm_seconds"`
	}
	r.Bind(&in)
	row := r.One("SELECT * FROM remediation_policies WHERE id=$1 FOR UPDATE", r.Resource)
	group := Str(row, "group_id")
	Visible(groupAllowed(r, group, "arm", "remediate"))
	groupActions(r, group, r.Item("group", "arm", group))
	Check(in.Revision == intField(row, "revision", 1), "策略已变化，请刷新")
	Check(Str(row, "creator") != r.Subject, "武装人不能是策略创建人（需要第二人武装）")
	state := Str(row, "state")
	if state == "armed" {
		Check(false, "策略已处于武装状态；如需重新武装请先暂停")
	}
	armSeconds := in.ArmSeconds
	if armSeconds == 0 {
		armSeconds = intField(row, "arm_seconds", 3600)
	}
	Require(armSeconds >= 300 && armSeconds <= 86400, "武装有效期需为 300 到 86400 秒")
	targets := As[[]Selection](row["targets"])
	spec := Spec{Template: Str(row, "template_id"), Version: intField(row, "template_version", 1), Targets: targets,
		Batch: intField(row, "batch_size", 1), Timeout: intField(row, "timeout_seconds", 20), Purpose: "remediation", Channels: As[[]string](row["channels"])}
	plan := build(r, spec)
	Require(len(plan.Program.Actions) == 1 && len(plan.Program.Checks) > 0, "自主处置策略缺少白名单动作或后置验证")
	digest := Digest(JSON(plan))
	parentJob := "arm-" + NewID()
	authority := r.Delegate(p.Manifest{Job: parentJob, Version: digest, Items: plan.items(r, "execute"), TTL: armSeconds, Triggers: true}, group)
	Check(authority.Group == group && authority.Subject == r.Subject, "机器授权归属异常")
	r.Exec(`UPDATE remediation_policies SET state='armed',armed_by=$1,armed_at=clock_timestamp(),expires_at=clock_timestamp()+make_interval(secs=>$2),
 arm_seconds=$2,plan=$3::jsonb,authority=$4::jsonb,updated_at=clock_timestamp(),revision=revision+1 WHERE id=$5 AND revision=$6`,
		r.Subject, armSeconds, string(JSON(plan)), string(JSON(authority)), r.Resource, in.Revision)
	r.Diff = M{"state": "armed", "seconds": armSeconds}
	return policyView(r.One("SELECT * FROM remediation_policies WHERE id=$1", r.Resource))
}

func pausePolicy(r *Request) any {
	var in struct {
		Revision int `json:"revision"`
	}
	r.Bind(&in)
	row := r.One("SELECT * FROM remediation_policies WHERE id=$1 FOR UPDATE", r.Resource)
	group := Str(row, "group_id")
	Visible(groupAllowed(r, group, "remediate", "arm"))
	if !groupAllowed(r, group, "remediate", "arm") {
		Permit(false)
	}
	Check(in.Revision == intField(row, "revision", 1), "策略已变化，请刷新")
	Check(Str(row, "state") == "armed", "策略当前未处于武装状态")
	revokePolicyDelegation(r, row["authority"])
	r.Exec(`UPDATE remediation_policies SET state='paused',authority=NULL,expires_at=NULL,updated_at=clock_timestamp(),revision=revision+1 WHERE id=$1 AND revision=$2`, r.Resource, in.Revision)
	r.Diff = M{"state": "paused"}
	return policyView(r.One("SELECT * FROM remediation_policies WHERE id=$1", r.Resource))
}

func policyCatalogForGroup(r *Request, group string) []M {
	rows := r.Rows(`SELECT r.id,r.name,r.group_id,s.version,s.program FROM records r JOIN scripts s ON s.template_id=r.id
  AND (r.data->>'active') ~ '^[1-9][0-9]*$' AND s.version=(r.data->>'active')::int
 WHERE r.kind='template' AND r.deleted_at IS NULL AND r.state='active' AND s.enabled AND s.review='accepted' AND r.group_id=$1
 ORDER BY r.name`, group)
	out := []M{}
	for _, row := range rows {
		prog := As[Program](row["program"])
		if len(prog.Actions) == 0 || !prog.Supports() || len(prog.Actions) > 1 {
			continue
		}
		acts := actionViews(prog.Actions)
		summary := "无标准动作"
		if len(acts) > 0 {
			summary = Str(acts[0], "label") + " → 验证 " + strings.Join(prog.Checks, " / ")
		}
		out = append(out, M{"id": row["id"], "name": row["name"], "version": row["version"], "risk": prog.Risk,
			"engine": prog.Engine, "checks": prog.Checks, "actions": acts, "summary": summary})
	}
	return out
}

func autonomyCatalog(r *Request) any {
	group := r.Query("group_id")
	Require(IsID(group), "组无效")
	if !groupAllowed(r, group, "remediate", "arm", "jobs") {
		Permit(false)
	}
	return M{"group_id": group, "templates": policyCatalogForGroup(r, group)}
}

func readAdvice(r *Request, group, incident, episode string, minutes int) (out M, ok bool) {
	Require(IsID(group) && IsID(incident) && IsID(episode), "需要有效的告警事件与轮次")
	q := url.Values{"group_id": {group}, "incident_id": {incident}, "episode_id": {episode}}
	if minutes > 0 {
		q.Set("minutes", strconv.Itoa(minutes))
	}
	ok = false
	func() {
		defer func() {
			if v := recover(); v != nil {
				_ = ProblemFor(v)
				ok = false
			}
		}()
		r.Read("aiops", "/remediation-advice?"+q.Encode(), &out)
		ok = true
	}()
	return out, ok
}

func autonomyAdvice(r *Request) any {
	group, incident, episode := r.Query("group_id"), r.Query("incident_id"), r.Query("episode_id")
	Require(IsID(group) && IsID(incident) && IsID(episode), "需要有效的组与告警轮次")
	if !groupAllowed(r, group, "remediate", "arm", "jobs") {
		Permit(false)
	}
	minutes := 60
	if raw := r.Query("minutes"); raw != "" {
		v, err := strconv.Atoi(raw)
		Require(err == nil && v >= 1 && v <= 240, "分钟范围无效")
		minutes = v
	}
	runbooks := policyCatalogForGroup(r, group)
	diagnosis, ok := readAdvice(r, group, incident, episode, minutes)
	if !ok {
		return M{"available": false, "error": "AI 诊断需要 aiops.group.analyze 权限，且告警/资产/监控来源当前可读；请确认授权后重试。", "runbooks": runbooks}
	}
	return M{"available": true, "diagnosis": diagnosis, "runbooks": runbooks}
}

// ----------------------------------------------------------------- runs ----

type alertSignal struct {
	Group       string    `json:"group_id"`
	Incident    string    `json:"incident_id"`
	Episode     string    `json:"episode_id"`
	Rule        string    `json:"rule_id"`
	Target      string    `json:"target_id"`
	Environment string    `json:"environment"`
	External    string    `json:"external_id"`
	Metric      string    `json:"metric"`
	Severity    string    `json:"severity"`
	Value       *float64  `json:"value,omitempty"`
	Occurred    time.Time `json:"occurred_at"`
}

func matchPolicyConditions(row M, sig alertSignal, plan Plan) bool {
	if env := Str(row, "match_environment"); env != "" && env != sig.Environment {
		return false
	}
	if rule := Str(row, "match_rule"); rule != "" && rule != sig.External {
		return false
	}
	if metric := Str(row, "match_metric"); metric != "" && metric != sig.Metric {
		return false
	}
	if sev := Str(row, "match_severity"); sev != "" && sev != sig.Severity {
		return false
	}
	return slices.Contains(plan.hostIDs(), sig.Target)
}

func recordRunEvent(r *Request, runID, actor, state, note string) {
	r.Exec("INSERT INTO remediation_events(run_id,actor,state,note) VALUES($1,$2,$3,$4)", runID, Text(actor, 120), state, Text(note, 400))
}

func insertPlanOutcomes(r *Request, plan Plan, jobID string) {
	for i, target := range plan.Targets {
		for n, step := range plan.Program.Steps() {
			r.Exec("INSERT INTO outcomes(job_id,server_id,step,batch,check_name) VALUES($1,$2,$3,$4,$5)", jobID, target.Host.Server, n+1, 1+i/plan.Spec.Batch, step.Name)
		}
	}
}

// triggerAutonomy is called inside T05's alert event transaction. It selects
// the first matching armed policy (priority then age) and, if cooldown and
// hourly rate allow, derives one child delegation for exactly one job.
func triggerAutonomy(r *Request, sig alertSignal) {
	Require(IsID(sig.Group) && IsID(sig.Incident) && IsID(sig.Episode) && IsID(sig.Target), "告警事件缺少有效范围")
	rows := r.Rows(`SELECT * FROM remediation_policies WHERE group_id=$1 AND state='armed' AND expires_at>now()
  ORDER BY priority DESC, created_at, id FOR UPDATE`, sig.Group)
	for _, row := range rows {
		plan := As[Plan](row["plan"])
		if len(plan.Program.Actions) != 1 || len(plan.Program.Checks) == 0 || !matchPolicyConditions(row, sig, plan) {
			continue
		}
		pid := Str(row, "id")
		if r.Exists("SELECT 1 FROM remediation_runs WHERE episode_id=$1 AND target_id=$2", sig.Episode, sig.Target) {
			continue
		}
		cooldown := intField(row, "cooldown_seconds", 0)
		if cooldown > 0 && r.Exists("SELECT 1 FROM remediation_runs WHERE policy_id=$1 AND target_id=$2 AND created_at>now()-make_interval(secs=>$3)", pid, sig.Target, cooldown) {
			continue
		}
		if r.Exists("SELECT 1 FROM (SELECT count(*) n FROM remediation_runs WHERE policy_id=$1 AND created_at>now()-interval '1 hour') x WHERE n>=$2", pid, intField(row, "max_per_hour", 1)) {
			continue
		}
		parent := As[Authority](row["authority"])
		if parent.Delegation == "" || !IsID(parent.Delegation) {
			continue
		}
		runID, jobID := NewID(), NewID()
		now := Now()
		snapshot := M{"group_id": sig.Group, "incident_id": sig.Incident, "episode_id": sig.Episode, "rule_id": sig.Rule,
			"external_id": sig.External, "target_id": sig.Target, "environment": sig.Environment, "metric": sig.Metric,
			"severity": sig.Severity, "value": sig.Value, "occurred_at": sig.Occurred}
		r.Exec(`INSERT INTO remediation_runs(id,policy_id,group_id,incident_id,episode_id,rule_id,external_id,target_id,environment,severity,metric,value,
  template_id,template_version,job_id,state,stage,alert_snapshot)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,'dispatching','dispatching',$16::jsonb)`,
			runID, pid, sig.Group, sig.Incident, sig.Episode, sig.Rule, sig.External, sig.Target, sig.Environment, sig.Severity, sig.Metric, sig.Value,
			Str(row, "template_id"), intField(row, "template_version", 1), jobID, string(JSON(snapshot)))
		var child Authority
		var failure any
		func() {
			defer func() {
				if v := recover(); v != nil {
					failure = v
					_ = ProblemFor(v)
				}
			}()
			child = r.Derive(parent, jobID)
			r.Authorize(child)
		}()
		if failure != nil {
			// The standing authority expired, was revoked, or its session ended
			// before dispatch. The policy must not keep claiming to be armed.
			r.Exec("UPDATE remediation_policies SET state='paused',authority=NULL,expires_at=NULL,updated_at=clock_timestamp(),revision=revision+1 WHERE id=$1", pid)
			recordRunEvent(r, runID, "automation", "failed", "长期授权已失效（可能已到期、被暂停或会话登出），请重新武装策略")
			r.Exec("UPDATE remediation_runs SET state='failed',stage='failed',detail='authority_unavailable',ended_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$1", runID)
			return
		}
		digest := Digest(JSON(plan))
		if child.Manifest.Version != digest || !slices.Equal(child.Manifest.Items, plan.items(r, "execute")) {
			Fail(500, "autonomy.binding", "自主处置授权与冻结计划不一致")
		}
		r.Exec(`INSERT INTO jobs(id,template_id,version,group_id,actor,request_id,receipt,authority,snapshot,digest,policy_id,remediation_run_id,state,expires_at)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9::jsonb,$10,$11,$12,'queued',$13)`,
			jobID, plan.Spec.Template, plan.Spec.Version, plan.Group, child.Subject, child.Request, r.Identity.Receipt,
			string(JSON(child)), string(JSON(plan)), digest, pid, runID, now.Add(time.Hour))
		insertPlanOutcomes(r, plan, jobID)
		note(r, jobID, "queued", "autonomy:"+pid)
		recordRunEvent(r, runID, "automation", "dispatching", "匹配告警（"+sig.External+" / "+sig.Severity+"）并派生一次性作业")
		r.Emit("audit", "autonomy.run.create", runID, M{"action": "autonomy.run.create", "resource": M{"type": "remediation_run", "id": runID},
			"result": "allowed", "receipt": r.Identity.Receipt, "policy_id": pid, "job_id": jobID})
		return
	}
}

// consumeAlert is the T05 boxed event consumer for remediation events. It is
// invoked inside Subscribe's inbox-dedup transaction, so a Rabbit redelivery
// cannot create a second run.
func consumeAlert(r *Request, ev p.Event) {
	Permit(r.Peer == "alert")
	Require(OneOf(ev.Type, "alert.remediation.opened.v1", "alert.remediation.recovered.v1"), "不支持的自主处置事件")
	if ev.Type == "alert.remediation.recovered.v1" {
		// Verification uses the action template's post-checks. Recovery events
		// are intentionally not used to claim success: a flapping alert may have
		// recovered without the remediation having taken effect.
		return
	}
	var sig alertSignal
	Decode(JSON(ev.Data), &sig)
	Require(sig.Incident == ev.Resource, "事件资源与告警事件不一致")
	triggerAutonomy(r, sig)
}

func runView(row M) M {
	return M{"id": row["id"], "policy_id": row["policy_id"], "policy_name": row["policy_name"], "group_id": row["group_id"],
		"incident_id": row["incident_id"], "episode_id": row["episode_id"], "rule_id": row["rule_id"], "external_id": row["external_id"],
		"target_id": row["target_id"], "environment": row["environment"], "severity": row["severity"], "metric": row["metric"], "value": row["value"],
		"template_id": row["template_id"], "template_version": row["template_version"], "template_name": row["template_name"],
		"job_id": row["job_id"], "job_state": row["job_state"], "job_reason": row["job_reason"],
		"state": row["state"], "stage": row["stage"], "detail": row["detail"],
		"created_at": row["created_at"], "updated_at": row["updated_at"], "ended_at": row["ended_at"]}
}

const runSelect = `SELECT rr.*,p.name policy_name,p.plan plan,p.cooldown_seconds,p.max_per_hour,p.match_environment,p.match_rule,p.match_metric,p.match_severity,p.priority,p.creator,
 j.state job_state,coalesce(j.reason,'') job_reason
 FROM remediation_runs rr JOIN remediation_policies p ON p.id=rr.policy_id LEFT JOIN jobs j ON j.id=rr.job_id`

func listRuns(r *Request) any {
	rows := r.Rows(runSelect + " ORDER BY rr.created_at DESC, rr.id LIMIT 1000")
	items := []M{}
	for _, row := range rows {
		if g := r.Query("group"); g != "" && row["group_id"] != g {
			continue
		}
		if p := r.Query("policy"); p != "" && row["policy_id"] != p {
			continue
		}
		if s := r.Query("state"); s != "" && row["state"] != s {
			continue
		}
		if q := strings.ToLower(strings.TrimSpace(r.Query("q"))); q != "" && !strings.Contains(strings.ToLower(Str(row, "policy_name")+" "+Str(row, "external_id")+" "+Str(row, "target_id")+" "+Str(row, "incident_id")), q) {
			continue
		}
		if !groupAllowed(r, Str(row, "group_id"), "remediate", "arm", "jobs") {
			continue
		}
		items = append(items, runView(row))
	}
	return r.List(items)
}

func runDetail(r *Request) any {
	row := r.One(runSelect+" WHERE rr.id=$1", r.Resource)
	Visible(groupAllowed(r, Str(row, "group_id"), "remediate", "arm", "jobs"))
	plan := As[Plan](row["plan"])
	out := runView(row)
	out["events"] = r.Rows("SELECT id,at,actor,state,note FROM remediation_events WHERE run_id=$1 ORDER BY at,id", r.Resource)
	out["alert_snapshot"] = row["alert_snapshot"]
	out["plan_summary"] = planSummary(plan)
	out["policy"] = M{"id": row["policy_id"], "name": row["policy_name"], "creator": row["creator"],
		"match_environment": row["match_environment"], "match_rule": row["match_rule"], "match_metric": row["match_metric"],
		"match_severity": row["match_severity"], "priority": row["priority"], "cooldown_seconds": row["cooldown_seconds"], "max_per_hour": row["max_per_hour"]}
	return out
}

func reconcileAutonomy(r *Request) {
	r.Exec("UPDATE remediation_policies SET state='expired',authority=NULL,updated_at=clock_timestamp(),revision=revision+1 WHERE state='armed' AND expires_at<=now()")
	rows := r.Rows(`SELECT rr.*,p.channels,p.name policy_name,j.state job_state,j.reason job_reason
  FROM remediation_runs rr JOIN remediation_policies p ON p.id=rr.policy_id JOIN jobs j ON j.id=rr.job_id
  WHERE rr.state IN ('dispatching','running') ORDER BY rr.updated_at LIMIT 50 FOR UPDATE OF rr`)
	for _, row := range rows {
		jobState := Str(row, "job_state")
		runID := Str(row, "id")
		current := Str(row, "state")
		next, stage, detail := "running", "action", "已派生作业，等待/执行白名单动作与后置验证"
		switch jobState {
		case "queued", "waiting", "running", "cancelling", "pending":
			// still in flight
		case "succeeded":
			next, stage, detail = "succeeded", "complete", "动作与后置验证检查均已通过"
		case "unknown":
			next, stage, detail = "unknown", "unknown", "作业结果待人工核验；占用保持 unknown，不自动重试"
		default:
			next, stage, detail = "failed", "failed", "作业未成功："+jobState
			if reason := Str(row, "job_reason"); reason != "" {
				detail += "（" + reason + "）"
			}
		}
		if current == next && stage == Str(row, "stage") {
			continue
		}
		if next == "succeeded" || next == "failed" || next == "unknown" {
			r.Exec("UPDATE remediation_runs SET state=$1,stage=$2,detail=$3,updated_at=clock_timestamp(),ended_at=clock_timestamp() WHERE id=$4 AND state IN ('dispatching','running')", next, stage, detail, runID)
			recordRunEvent(r, runID, "automation", next, detail)
			label := map[string]string{"succeeded": "自主处置成功", "failed": "自主处置失败", "unknown": "自主处置待核验"}[next]
			channels := As[[]string](row["channels"])
			group := Str(row, "group_id")
			r.Notify(runID, NewID(), p.Audience{Item: r.Item("group", "jobs", group), Group: group}, channels, "RM-"+runID[:8], label, "/automation/autonomy?id="+runID)
		} else {
			first := current == "dispatching"
			r.Exec("UPDATE remediation_runs SET state='running',stage='action',updated_at=clock_timestamp() WHERE id=$1 AND state='dispatching'", runID)
			if first {
				recordRunEvent(r, runID, "automation", "running", "作业已进入调度/执行："+jobIDOf(row))
			}
		}
	}
}

func jobIDOf(row M) string {
	if s := Str(row, "job_id"); s != "" {
		return s[:8]
	}
	return "—"
}

func autonomyRoutes(s *Server) {
	s.API("GET", "autonomy/catalog", "autonomy.catalog", autonomyCatalog)
	s.API("GET", "autonomy/advice", "autonomy.advice", autonomyAdvice)
	s.API("GET", "autonomy/policies", "autonomy.policy.list", listPolicies)
	s.API("GET", "autonomy/policies/{id}", "autonomy.policy.read", policyDetail)
	s.API("POST", "autonomy/policies", "autonomy.policy.create", createPolicy)
	s.API("PUT", "autonomy/policies/{id}", "autonomy.policy.update", editPolicy)
	s.API("POST", "autonomy/policies/{id}/arm", "autonomy.policy.arm", armPolicy)
	s.API("POST", "autonomy/policies/{id}/pause", "autonomy.policy.pause", pausePolicy)
	s.API("GET", "autonomy/runs", "autonomy.run.list", listRuns)
	s.API("GET", "autonomy/runs/{id}", "autonomy.run.read", runDetail)
	s.Subscribe(consumeAlert)
}
