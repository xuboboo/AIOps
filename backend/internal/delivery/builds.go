package delivery

import (
	"encoding/json"
	. "github.com/xuboboo/AIOps/backend/internal/delivery/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"strings"
	"time"
)

type request struct {
	Ref       string            `json:"ref"`
	Parameter string            `json:"parameter"`
	Revision  int               `json:"revision"`
	Inputs    map[string]string `json:"inputs"`
}
type trigger struct{ kind, id, digest, commit, previous string }

func note(r *Request, id, kind, stage, state string) {
	r.Exec("INSERT INTO run_events(run_id,kind,actor,stage,state,request_id) VALUES($1,$2,$3,$4,$5,$6)", id, kind, r.Subject, stage, state, r.ID)
}
func access(a Authority) p.Access {
	items := slices.DeleteFunc(slices.Clone(a.Manifest.Items), func(it p.Item) bool { return it.Type == "connection" })
	return p.Access{Group: a.Group, Items: items, Job: a.Manifest.Job, Version: a.Manifest.Version, Delegation: a.Delegation}
}
func launch(r *Request, v Record, in request, event trigger) any {
	cfg, digest := current(r, v)
	Check(v.Revision == in.Revision, "只能构建当前生效的版本")
	repo := r.Fetch("repository", cfg.Repo, false)
	Check(repo.State == "active" && repo.Group == v.Group && repo.Data["project_id"] == cfg.Project, "项目或代码仓库已改变")
	items := buildItems(r, v, repo)
	automatic := OneOf(event.kind, "webhook", "schedule")
	if !automatic {
		same(r, v.Group, items...)
		Permit(cfg.Recipe.Manual)
	}
	existing := r.Rows("SELECT id,event_digest FROM builds WHERE pipeline_id=$1 AND trigger_type=$2 AND event_id=$3", v.ID, event.kind, event.id)
	if len(existing) != 0 {
		Check(event.digest == existing[0]["event_digest"], "事件标识与原始载荷不一致")
		return M{"duplicate": true, "id": existing[0]["id"]}
	}
	Check(!running(r, v.ID), "当前流水线仍有构建或待核验结果")
	if in.Parameter == "" {
		in.Parameter = cfg.Recipe.Parameters[0]
	}
	if !slices.Contains(cfg.Recipe.Parameters, in.Parameter) {
		guard(r)
	}
	if in.Ref == "" {
		in.Ref = "refs/heads/" + cfg.Branch
	}
	inputs, validInputs := cfg.Recipe.Resolve(in.Inputs)
	if !validInputs {
		Fail(400, "inputs", "构建参数不符合流水线定义")
	}
	id := NewID()
	var a Authority
	if automatic {
		row := r.One("SELECT * FROM pipelines WHERE id=$1 AND live=$2 AND trigger_authority IS NOT NULL", v.ID, v.Revision)
		parent := As[Authority](row["trigger_authority"])
		Permit(parent.Manifest.Version == digest && parent.Group == v.Group && slices.Equal(parent.Manifest.Items, items))
		a = r.Derive(parent, id)
	} else {
		a = r.Delegate(p.Manifest{Job: id, Version: digest, Items: items, TTL: 3600}, v.Group)
	}
	refs := readRefs(r, repo, access(a))
	commit := refs.resolve(in.Ref)
	Require(SHA.MatchString(commit), "分支、标签或指定提交不可用")
	if event.commit != "" {
		Check(commit == event.commit, "远端提交与事件不一致，请重新核对")
	}
	if event.kind == "schedule" && cfg.Recipe.SkipUnchanged && r.Exists("SELECT 1 FROM pipelines WHERE id=$1 AND last_commit=$2", v.ID, commit) {
		note(r, v.ID, "schedule", "unchanged", "skipped")
		return M{"skipped": true}
	}
	var source Source
	sourceKind := "single"
	if directRepo(repo) {
		source = directSource(r, repo, commit)
		sourceKind = "archive"
	} else {
		git(r, repo, access(a), "git_source", M{"commit": commit}, &source)
	}
	if source.Commit != commit || sourceKind == "single" && !SafeSource(source.Main) || sourceKind == "archive" && len(source.Archive) == 0 {
		guard(r)
	}
	body := source.Main
	if sourceKind == "archive" {
		body = source.Archive
	}
	ref := r.Storage().Put(r, "sources", id, body)
	row := r.One(`INSERT INTO builds(id,project_id,pipeline_id,version,repository_id,actor,request_id,receipt,trigger_type,event_id,event_digest,
 commit_id,ref,parameter,source,source_kind,inputs,authority,state,previous_build)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,'queued',nullif($19,'')) RETURNING id,seq,state,commit_id,version,request_id`,
		id, cfg.Project, v.ID, v.Revision, repo.ID, a.Subject, r.ID, r.Identity.Receipt, event.kind, event.id, event.digest, commit, in.Ref, in.Parameter, ref, sourceKind, inputs, a, event.previous)
	for i, st := range cfg.Recipe.Steps {
		mode := cfg.Recipe.Mode
		if st.Kind == "image" {
			mode = "buildkit"
		}
		r.Exec("INSERT INTO build_steps(build_id,step,kind,mode,state) VALUES($1,$2,$3,$4,'pending')", id, i+1, st.Kind, mode)
	}
	r.Exec("UPDATE pipelines SET last_commit=$1 WHERE id=$2", commit, v.ID)
	r.Resource = id
	note(r, id, "build", "request", "queued")
	r.Status = 201
	return row
}
func manual(r *Request) any {
	var in request
	input(r, &in)
	v := loadPipe(r, r.Resource, "build", true)
	return launch(r, v, in, trigger{kind: "manual", id: NewID(), digest: Digest(JSON(in))})
}
func hook(r *Request) any {
	id := r.Query("pipeline")
	Require(IsID(id), "流水线标识无效")
	r.Resource = id
	r.VerifyHook(id)
	v := r.Fetch("pipeline", id, true)
	cfg, _ := current(r, v)
	Permit(r.Exists("SELECT 1 FROM pipelines WHERE id=$1 AND hook_enabled AND trigger_authority IS NOT NULL", id))
	var data struct {
		Ref, After string
		Repository struct {
			URL string `json:"clone_url"`
		}
		Commits     []struct{ Added, Modified, Removed []string }
		Action      string
		PullRequest struct {
			Merged bool
			Commit string `json:"merge_commit_sha"`
			Base   struct{ Ref string }
		} `json:"pull_request"`
	}
	Require(json.Unmarshal(r.Raw(), &data) == nil, "事件不可解析")
	repo := r.Fetch("repository", cfg.Repo, false)
	Permit(sameGitRepositoryURL(data.Repository.URL, Str(repo.Data, "url")))
	delivery := r.R.Header.Get("X-GitHub-Delivery")
	eventType := r.R.Header.Get("X-GitHub-Event")
	Require(Label.MatchString(delivery), "需要事件编号")
	name := "push"
	switch {
	case eventType == "pull_request" && data.Action == "closed" && data.PullRequest.Merged:
		name = "merge"
		data.After = data.PullRequest.Commit
		data.Ref = "refs/heads/" + data.PullRequest.Base.Ref
	case eventType == "push" && strings.HasPrefix(data.Ref, "refs/tags/"):
		name = "tag"
	case eventType == "push" && strings.HasPrefix(data.Ref, "refs/heads/"):
	default:
		Fail(400, "event", "不支持的 Git 事件")
	}
	Require(SHA.MatchString(data.After) && ValidRef(data.Ref), "事件未绑定有效提交")
	matches := cfg.Recipe.Path == ""
	for _, entry := range data.Commits {
		matches = matches || slices.Contains(entry.Modified, cfg.Recipe.Path) || slices.Contains(entry.Added, cfg.Recipe.Path) || slices.Contains(entry.Removed, cfg.Recipe.Path)
	}
	if !slices.Contains(cfg.Recipe.Events, name) || cfg.Recipe.Reference != "" && cfg.Recipe.Reference != data.Ref || !matches {
		return M{"skipped": true}
	}
	// The delivery header is not covered by a GitHub signature. Bind both the
	// payload digest and the delivery ID to prevent replay with a renamed header.
	digest := Digest(r.Raw())
	old := r.Rows("SELECT id,event_id,event_digest FROM builds WHERE pipeline_id=$1 AND trigger_type='webhook' AND (event_id=$2 OR event_digest=$3)", v.ID, delivery, digest)
	if len(old) > 0 {
		Check(len(old) == 1 && old[0]["event_digest"] == digest, "重复事件载荷冲突")
		return M{"duplicate": true, "id": old[0]["id"]}
	}
	return launch(r, v, request{Ref: data.Ref, Revision: v.Revision}, trigger{kind: "webhook", id: delivery, digest: digest, commit: data.After})
}
func scheduled(r *Request, id string) {
	v := r.Fetch("pipeline", id, true)
	jobs := r.Rows("SELECT next_trigger FROM pipelines WHERE id=$1 AND next_trigger<=now() AND trigger_authority IS NOT NULL FOR UPDATE SKIP LOCKED", id)
	if len(jobs) == 0 {
		return
	}
	cfg, _ := current(r, v)
	interval := cfg.Recipe.Interval
	Check(interval > 0, "定时计划已撤销")
	r.Exec("UPDATE pipelines SET next_trigger=clock_timestamp()+make_interval(mins=>$1),blocked_reason=NULL WHERE id=$2", interval, id)
	if running(r, id) {
		note(r, id, "schedule", "overlap", "skipped")
		return
	}
	at := jobs[0]["next_trigger"].(time.Time).UTC().Format(time.RFC3339)
	launch(r, v, request{Revision: v.Revision}, trigger{kind: "schedule", id: Hash(at), digest: Hash(at)})
}
func buildRow(r *Request, id string, lock bool) M {
	q := "SELECT * FROM builds WHERE id=$1"
	if lock {
		q += " FOR UPDATE"
	}
	return r.One(q, id)
}
func publicBuild(r *Request, row M, details bool) M {
	delete(row, "authority")
	delete(row, "receipt")
	delete(row, "source")
	delete(row, "event_digest")
	delete(row, "next_check")
	if details {
		id := Str(row, "id")
		row["steps"] = r.Rows("SELECT * FROM build_steps WHERE build_id=$1 ORDER BY step", id)
		row["events"] = r.Rows("SELECT * FROM run_events WHERE run_id=$1 ORDER BY at", id)
		row["notices"] = r.Notices(id)
		row["artifacts"] = r.Rows("SELECT id,name,digest,bytes,kind FROM artifacts WHERE build_id=$1 AND retired_at IS NULL", id)
		if code := Str(row, "reason"); code != "" {
			row["diagnosis"] = diagnosis(code)
		}
	}
	return row
}
func builds(r *Request) any {
	rows := r.Rows(`SELECT b.*,v.name FROM builds b JOIN records v ON v.id=b.pipeline_id
 WHERE ($1='' OR b.pipeline_id=$1) AND ($2='' OR b.state=$2) AND ($3='' OR strpos(lower(v.name),lower($3))>0 OR b.request_id=$3)
 ORDER BY b.seq DESC`, r.Query("pipeline"), r.Query("state"), r.Query("q"))
	out := []M{}
	ids, wanted := []string{}, map[string]bool{}
	for _, row := range rows {
		if id := Str(row, "pipeline_id"); !wanted[id] {
			wanted[id], ids = true, append(ids, id)
		}
	}
	// Every pipeline behind these builds is read in one query.
	pipes := map[string]Record{}
	for _, v := range r.Candidates([]string{"pipeline"}, "id=ANY($2::text[])", ids) {
		pipes[v.ID] = v
	}
	for _, id := range ids {
		Visible(pipes[id].ID != "")
	}
	// Builds of one pipeline are judged by one decision about that pipeline.
	ok := listing(r, rows, func(row M) string { return pipes[Str(row, "pipeline_id")].Group }, func(row M) []p.Item {
		return viewItems(r, pipes[Str(row, "pipeline_id")], "read")
	})
	for i, row := range rows {
		if ok[i] {
			out = append(out, publicBuild(r, row, false))
		}
	}
	return r.List(out)
}
func build(r *Request) any {
	row := buildRow(r, r.Resource, false)
	pipe := loadPipe(r, Str(row, "pipeline_id"), "read", false)
	same(r, pipe.Group, viewItems(r, pipe, "log")...)
	row["group_id"] = pipe.Group
	return publicBuild(r, row, true)
}

// The investigation API never returns command output, source or trigger data.
func buildSummary(r *Request) any {
	row := r.One(`SELECT id, pipeline_id, version, phase, state, reason, ended_at FROM builds WHERE id=$1`, r.Resource)
	pipe := loadPipe(r, Str(row, "pipeline_id"), "read", false)
	same(r, pipe.Group, viewItems(r, pipe, "log")...)
	same(r, pipe.Group, viewItems(r, pipe, "analyze")...)
	Check(OneOf(Str(row, "state"), "failed", "denied", "timeout") && row["ended_at"] != nil, "只能排查已确认结束的失败构建")
	phase := Str(row, "phase")
	if !OneOf(phase, "pull", "validate", "dependencies", "compile", "test", "image", "archive", "wait") {
		phase = "dispatch"
	}
	return M{"id": r.Resource, "group_id": pipe.Group, "version": row["version"], "ended_at": row["ended_at"],
		"phase": phase, "state": row["state"], "category": diagnosis(Str(row, "reason"))["category"]}
}
func retry(r *Request) any {
	var v struct{ Mode string }
	input(r, &v)
	Require(OneOf(v.Mode, "commit", "latest"), "仅允许从头重跑，并明确提交来源")
	row := buildRow(r, r.Resource, false)
	pipe := loadPipe(r, Str(row, "pipeline_id"), "retry", true)
	Check(OneOf(Str(row, "state"), "succeeded", "failed", "cancelled", "denied", "timeout"), "原执行状态尚未确认")
	ref := Str(row, "commit_id")
	if v.Mode == "latest" {
		ref = "refs/heads/" + Str(pipe.Data, "branch")
	}
	return launch(r, pipe, request{Ref: ref, Parameter: Str(row, "parameter"), Revision: pipe.Revision, Inputs: As[map[string]string](row["inputs"])}, trigger{kind: v.Mode, id: NewID(), digest: Digest(r.Raw()), previous: r.Resource})
}
func cancelBuild(r *Request) any {
	var in struct{ Reason string }
	input(r, &in)
	Require(OneOf(in.Reason, "input_changed", "duplicate", "maintenance", "incident"), "需要选择取消原因")
	row := buildRow(r, r.Resource, true)
	loadPipe(r, Str(row, "pipeline_id"), "cancel", false)
	Check(OneOf(Str(row, "state"), "queued", "waiting", "running"), "构建已结束或待核验")
	next := "cancelled"
	if row["state"] != "queued" && r.StatusOf(r.Resource, true).State != "cancelled" {
		next = "cancelling"
	}
	r.Exec(`UPDATE builds SET state=$1,cancel_reason=$2,cancelled_by=$3,cancelled_at=now(),
 ended_at=CASE WHEN $1='cancelled' THEN now() END,next_check=now() WHERE id=$4`, next, in.Reason, r.Subject, r.Resource)
	if next == "cancelled" {
		r.Exec("UPDATE build_steps SET state='skipped' WHERE build_id=$1 AND state='pending'", r.Resource)
	}
	note(r, r.Resource, "build", "cancel", next)
	return M{"state": next}
}
func diagnosis(code string) M {
	category := "environment"
	advice := "核对专用节点在线状态、能力和区域后重新提交"
	switch code {
	case "policy", "validation":
		category = "policy"
		advice = "检查受限源代码规范和步骤版本"
	case "access":
		category = "permission"
		advice = "复核发起人、触发授权和连接状态"
	case "compile", "test":
		category = "code"
		advice = "查看失败步骤和已锁定提交"
	case "digest", "archive":
		category = "artifact"
		advice = "核对制品摘要和归档可用性"
	case "unknown":
		advice = "先核验节点及资源清理情况，暂停重跑"
	}
	return M{"category": category, "advice": advice, "can_retry": OneOf(code, "timeout", "engine", "unavailable")}
}
