package delivery

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	"github.com/xuboboo/AIOps/backend/pkg/targetv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
)

type plan struct {
	Group         string          `json:"group_id"`
	Project       string          `json:"project_id"`
	App           string          `json:"application_id"`
	Env           string          `json:"environment_id"`
	Target        targetv1.Target `json:"target"`
	Action        string          `json:"action"`
	Origin        string          `json:"origin"`
	Previous      string          `json:"previous_id"`
	Before        string          `json:"before"`
	Artifact      string          `json:"artifact_id"`
	Digest        string          `json:"digest"`
	Build         string          `json:"build_id"`
	Justification string          `json:"justification"`
}

func createEnv(r *Request) any {
	var v struct {
		Name    string
		App     string `json:"application_id"`
		Server  string `json:"server_id"`
		Account string `json:"account_id"`
	}
	input(r, &v)
	app := r.Get("application", v.App, "read")
	r.CanCreate("environment", app.Group)
	t := targetv1.Resolve(r, v.Server, v.Account, app.Group)
	same(r, app.Group, append(t.Items(r.S.Name), r.Item("project", "edit", Str(app.Data, "project_id")), r.Item("application", "read", app.ID))...)
	Check(t.Host.User == "publisher", "需要独立的测试发布账号")
	name := Text(v.Name, 96)
	return r.Create("environment", name, app.Group, r.Key(v.App, name), "active", M{"application_id": v.App, "target": t})
}
func environmentView(r *Request, v Record) Record {
	t := As[targetv1.Target](v.Data["target"])
	v.Data = M{"application_id": v.Data["application_id"], "server_id": t.Host.Server, "region": t.Host.Region}
	return v
}
func live(r *Request, app, env string) (string, string, string) {
	rows := r.Rows(`SELECT x.id,a.digest,coalesce(y.artifact_id,'') rollback_artifact FROM live_releases l
 JOIN releases x ON x.id=l.release_id JOIN artifacts a ON a.id=x.artifact_id LEFT JOIN releases y ON x.previous_id=y.id
 WHERE l.application_id=$1 AND l.environment_id=$2`, app, env)
	if len(rows) == 0 {
		return "", "", ""
	}
	return Str(rows[0], "id"), Str(rows[0], "digest"), Str(rows[0], "rollback_artifact")
}
func (v plan) readers(r *Request) []p.Item {
	return []p.Item{r.Item("application", "read", v.App), r.Item("environment", "read", v.Env), r.Item("project", "read", v.Project)}
}
func (v plan) applicants(r *Request) []p.Item {
	return append(append(v.readers(r), v.Target.Items(r.S.Name)...),
		r.Item("application", v.Action, v.App), r.Item("environment", v.Action, v.Env), r.Item("project", "use", v.Project))
}
func (v plan) items(r *Request, id, op string) []p.Item {
	rights := v.readers(r)
	if op == "create" {
		rights = v.applicants(r)
	}
	return append(rights, r.Item("release", "read", id), r.Item("release", op, id))
}
func draft(r *Request) any {
	var v struct {
		App                   string `json:"application_id"`
		Env                   string `json:"environment_id"`
		Artifact              string `json:"artifact_id"`
		Build                 string `json:"build_id"`
		Action, Justification string
	}
	input(r, &v)
	Require(OneOf(v.Action, "publish", "rollback"), "发布类型不合法")
	app := r.Get("application", v.App, "read")
	env := r.Get("environment", v.Env, "read")
	Permit(env.Group == app.Group && env.Data["application_id"] == app.ID)
	target := As[targetv1.Target](env.Data["target"])
	cfg := plan{Group: app.Group, App: app.ID, Env: env.ID, Target: target, Project: Str(app.Data, "project_id"),
		Action: v.Action, Origin: "center", Justification: Text(v.Justification, 240)}
	r.CanCreate("release", app.Group)
	same(r, cfg.Group, cfg.applicants(r)...)
	var rollback string
	cfg.Previous, cfg.Before, rollback = live(r, app.ID, env.ID)
	if v.Action == "rollback" {
		Require(v.Artifact == "" && v.Build == "", "回滚版本必须由服务端确定")
		Check(rollback != "", "没有可回滚的前一版本")
		v.Artifact = rollback
	}
	file := artifact(r, v.Artifact, true)
	Permit(file["project_id"] == cfg.Project)
	Check(file["kind"] != "oci", "此目标只接受文件制品")
	cfg.Artifact = v.Artifact
	cfg.Digest = Str(file, "digest")
	cfg.Build = Str(file, "build_id")
	if v.Build != "" {
		Require(cfg.Build == v.Build, "来源不一致")
		b := buildRow(r, v.Build, false)
		loadPipe(r, Str(b, "pipeline_id"), "read", false)
		Check(b["state"] == "succeeded", "没有成功的构建结果")
		cfg.Origin = "pipeline"
	}
	Check(cfg.Before != cfg.Digest, "目标已是此版本")
	verifyArtifact(r, file)
	sum := Digest(JSON(cfg))
	rec := r.Create("release", app.Name+" / "+env.Name, app.Group, "", "draft", M{"digest": sum})
	r.Exec(`INSERT INTO releases(id,actor,action,origin,artifact_id,application_id,environment_id,previous_id,snapshot,digest)
  VALUES($1,$2,$3,$4,$5,$6,$7,nullif($8,''),$9,$10)`, rec.ID, r.Subject, cfg.Action, cfg.Origin, cfg.Artifact, cfg.App, cfg.Env, cfg.Previous, cfg, sum)
	note(r, rec.ID, "release", "create", "draft")
	return M{"id": rec.ID, "digest": sum, "state": "draft"}
}
func releaseRow(r *Request, id string, lock bool) M {
	q := "SELECT * FROM releases WHERE id=$1"
	if lock {
		q += " FOR UPDATE"
	}
	return r.One(q, id)
}
func snapshot(row M) plan {
	cfg := As[plan](row["snapshot"])
	Check(Digest(JSON(cfg)) == row["digest"] && cfg.App == row["application_id"] && cfg.Env == row["environment_id"] &&
		cfg.Artifact == row["artifact_id"] && cfg.Action == row["action"] && cfg.Previous == Str(row, "previous_id"), "发布计划已变化")
	return cfg
}
func (v plan) current(r *Request) M {
	env := r.Fetch("environment", v.Env, false)
	app := r.Fetch("application", v.App, false)
	Permit(app.Group == v.Group && app.Data["project_id"] == v.Project && env.Group == v.Group && env.Data["application_id"] == v.App &&
		app.State == "active" && env.State == "active" && v.Target == As[targetv1.Target](env.Data["target"]))
	previous, before, rollback := live(r, v.App, v.Env)
	Check(previous == v.Previous && v.Before == before && (v.Action != "rollback" || rollback == v.Artifact), "已有更新发布，需重新申请")
	file := artifact(r, v.Artifact, false)
	Check(file["project_id"] == v.Project && file["digest"] == v.Digest, "制品不一致")
	return file
}
func publicRelease(r *Request, row M, details bool) M {
	v := snapshot(row)
	for _, key := range []string{"snapshot", "authority", "approval", "receipt", "next_check", "notified"} {
		delete(row, key)
	}
	row["before"] = v.Before
	row["after"] = v.Digest
	row["project_id"] = v.Project
	row["server_id"] = v.Target.Host.Server
	row["build_id"] = v.Build
	if details {
		row["justification"] = v.Justification
		row["configuration"] = r.Exists("SELECT 1 FROM artifacts WHERE id=$1 AND name LIKE '%.config.json'", v.Artifact)
		row["events"] = r.Rows("SELECT stage,state,actor,at,request_id FROM run_events WHERE run_id=$1 ORDER BY at", row["id"])
		row["account_id"] = v.Target.Host.Account
		row["region"] = v.Target.Host.Region
	}
	return row
}
func releases(r *Request) any {
	rows := r.Rows(`SELECT x.*,a.name application,e.name environment,coalesce(l.release_id=x.id,false) live
 FROM releases x JOIN records a ON a.id=x.application_id JOIN records e ON e.id=x.environment_id
 LEFT JOIN live_releases l ON l.application_id=a.id AND l.environment_id=e.id
 WHERE ($1='' OR x.state=$1) AND ($2='' OR x.application_id=$2) ORDER BY x.created_at DESC`, r.Query("state"), r.Query("application"))
	type entry struct {
		plan plan
		id   string
	}
	entries := make([]entry, len(rows))
	for i, row := range rows {
		entries[i] = entry{snapshot(row), Str(row, "id")}
	}
	ok := listing(r, entries, func(e entry) string { return e.plan.Group }, func(e entry) []p.Item {
		return append(e.plan.readers(r), r.Item("release", "read", e.id))
	})
	out := []M{}
	for i, row := range rows {
		if ok[i] {
			out = append(out, publicRelease(r, row, false))
		}
	}
	return r.List(out)
}
func release(r *Request) any {
	var d p.Decision
	r.Platform("authorize", M{"permission": "delivery.release.read", "resource": M{"type": "release", "id": r.Resource}}, &d)
	row := releaseRow(r, r.Resource, false)
	v := snapshot(row)
	Permit(d.Allow && d.Subject == r.Subject && d.Owner == v.Group && slices.Contains(d.Groups, v.Group))
	same(r, v.Group, v.readers(r)...)
	return publicRelease(r, row, true)
}
func submit(r *Request) any {
	var in struct{ Digest string }
	input(r, &in)
	row := releaseRow(r, r.Resource, true)
	cfg := snapshot(row)
	Permit(r.Subject == row["actor"])
	Check(row["state"] == "draft" && in.Digest == row["digest"], "草稿不可提交或摘要不符")
	items := cfg.items(r, r.Resource, "create")
	same(r, cfg.Group, items...)
	verifyArtifact(r, cfg.current(r))
	a := r.Delegate(p.Manifest{Job: r.Resource, Version: in.Digest, Items: items, TTL: 3600}, cfg.Group)
	cfg.Target.Recheck(r, a)
	r.Exec(`UPDATE releases SET requested_at=clock_timestamp(),authority=$1,receipt=$2,request_id=$3,state='pending' WHERE id=$4`, a, r.Identity.Receipt, r.ID, r.Resource)
	note(r, r.Resource, "release", "submit", "pending")
	return M{"state": "pending", "id": r.Resource}
}
func checkActor(r *Request, row M, cfg plan, review bool) Authority {
	actor := As[Authority](row["authority"])
	id := Str(row, "id")
	Permit(actor.Manifest.Version == row["digest"] && actor.Request == row["request_id"] && actor.Manifest.Job == id && actor.Subject == row["actor"] &&
		actor.Group == cfg.Group && slices.Equal(actor.Manifest.Items, cfg.items(r, id, "create")))
	r.Authorize(actor)
	if review {
		reviewer := As[Authority](row["approval"])
		Permit(actor.Subject != reviewer.Subject && reviewer.Subject == row["reviewer"] && reviewer.Group == cfg.Group &&
			reviewer.Manifest.Job == id+"-approval" && reviewer.Manifest.Version == row["digest"] && slices.Equal(reviewer.Manifest.Items, cfg.items(r, id, "approve")))
		r.Authorize(reviewer)
	}
	cfg.Target.Recheck(r, actor)
	return actor
}
func approve(r *Request) any {
	var in struct {
		Digest, Reason string
		Allow          bool
	}
	input(r, &in)
	row := releaseRow(r, r.Resource, true)
	cfg := snapshot(row)
	Permit(r.Subject != row["actor"])
	items := cfg.items(r, r.Resource, "approve")
	same(r, cfg.Group, items...)
	Check(row["state"] == "pending" && row["digest"] == in.Digest, "待审批申请不存在或计划已变化")
	state := "rejected"
	var approval any
	if in.Allow {
		checkActor(r, row, cfg, false)
		verifyArtifact(r, cfg.current(r))
		approval = r.Delegate(p.Manifest{Job: r.Resource + "-approval", Version: in.Digest, Items: items, TTL: 3600}, cfg.Group)
		state = "queued"
	}
	r.Exec(`UPDATE releases SET reviewer=$1,reviewed_at=clock_timestamp(),approval=$2,state=$3,decision=$4,
  ended_at=CASE WHEN $3='rejected' THEN now() END WHERE id=$5`, r.Subject, approval, state, Text(in.Reason, 240), r.Resource)
	note(r, r.Resource, "release", "approval", state)
	return M{"state": state}
}
