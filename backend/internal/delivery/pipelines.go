package delivery

import (
	. "github.com/xuboboo/AIOps/backend/internal/delivery/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"strings"
	"time"
)

type Pipeline struct {
	Name        string `json:"name"`
	Repo        string `json:"repository_id"`
	Branch      string `json:"branch"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Owner       string `json:"owner"`
}
type Profile struct {
	Pipeline
	Project string `json:"project_id"`
	Recipe  Recipe `json:"recipe"`
}

func viewItems(r *Request, v Record, action string) []p.Item {
	view := action
	if action == "read" {
		view = "pipelines"
	}
	return []p.Item{r.Item("group", view, v.Group), r.Item("pipeline", action, v.ID),
		r.Item("repository", "read", Str(v.Data, "repository_id")), r.Item("project", "read", Str(v.Data, "project_id"))}
}
func loadPipe(r *Request, id, action string, lock bool) Record {
	v := r.Fetch("pipeline", id, lock)
	if action == "read" {
		Visible(allowed(r, v.Group, viewItems(r, v, action)...))
	} else {
		same(r, v.Group, viewItems(r, v, action)...)
	}
	return v
}
func (v *Pipeline) validate(r *Request, g, project string) {
	Require(IsID(v.Owner) && ValidRef(v.Branch) && len(v.Description) <= 600, "负责人、分支或说明不合法")
	v.Name = Text(v.Name, 80)
	Check(len(r.Recipients(r.Item("project", "read", project), g, v.Owner)) == 1, "负责人需具备项目读取权限")
}
func state(enabled bool) string {
	if enabled {
		return "active"
	}
	return "disabled"
}
func version(r *Request, v Record, n int) M {
	row := r.One("SELECT * FROM versions WHERE id=$1 AND version=$2", v.ID, n)
	cfg := As[Profile](row["content"])
	Check(cfg.Recipe.Valid() && Digest(JSON(cfg)) == row["digest"], "版本摘要无效")
	return row
}
func current(r *Request, v Record) (Profile, string) {
	row := version(r, v, v.Revision)
	profile := As[Profile](row["content"])
	Check(profile.Enabled && v.State == "active" && r.Exists("SELECT 1 FROM pipelines WHERE id=$1 AND live=$2", v.ID, v.Revision), "该流水线已停用或版本已变化")
	return profile, Str(row, "digest")
}
func writeVersion(r *Request, v Record, profile Profile, summary string, restored int) {
	r.Exec(`INSERT INTO versions(id,version,content,actor,summary,digest,restored_from)
 VALUES($1,$2,$3,$4,$5,$6,nullif($7::int,0))`, v.ID, v.Revision, profile, r.Subject, summary, Digest(JSON(profile)), restored)
}
func createPipeline(r *Request) any {
	var value Pipeline
	input(r, &value)
	repo := r.Get("repository", value.Repo, "read")
	project := Str(repo.Data, "project_id")
	same(r, repo.Group, r.Item("project", "read", project), r.Item("repository", "read", repo.ID))
	value.validate(r, repo.Group, project)
	r.CanCreate("pipeline", repo.Group)
	refs := readRefs(r, repo, p.Access{Group: repo.Group, Items: []p.Item{r.Item("repository", "read", repo.ID)}})
	Check(refs.Branches[value.Branch] != "", "请选择有效的默认分支")
	cfg := Profile{value, project, Default()}
	v := r.Create("pipeline", value.Name, repo.Group, r.Key(project, value.Name), state(value.Enabled), Map(cfg))
	r.Exec("INSERT INTO pipelines(id,live) VALUES($1,1)", v.ID)
	writeVersion(r, v, cfg, "初始版本", 0)
	return v
}
func running(r *Request, id string) bool {
	return r.Exists("SELECT 1 FROM builds WHERE pipeline_id=$1 AND state IN ('queued','waiting','running','unknown','cancelling','confirm')", id)
}
func editPipeline(r *Request) any {
	var in struct {
		Revision int
		Content  Profile
		Summary  string
		Rollback int
	}
	input(r, &in)
	action := "edit"
	if in.Rollback > 0 {
		action = "rollback"
		r.Action = "pipeline.rollback"
	}
	v := loadPipe(r, r.Resource, action, true)
	Check(!running(r, v.ID), "流水线有在途或待核验的构建，无法修改或回滚")
	cfg := in.Content
	if in.Rollback > 0 {
		Require(in.Rollback < v.Revision, "只能恢复历史版本")
		cfg = As[Profile](version(r, v, in.Rollback)["content"])
	}
	Check(cfg.Repo == v.Data["repository_id"] && cfg.Project == v.Data["project_id"], "不能变更所属仓库和项目")
	cfg.Pipeline.validate(r, v.Group, cfg.Project)
	if !cfg.Recipe.Valid() {
		guard(r)
	}
	if cfg.Recipe.Mode == "native" && strings.TrimSpace(cfg.Recipe.Region) == "" {
		Fail(400, "node", "请选择专用构建节点")
	}
	if !slices.Equal(cfg.Recipe.Channels, As[Profile](v.Data).Recipe.Channels) {
		same(r, v.Group, viewItems(r, v, "notify")...)
	}
	v.Name = cfg.Name
	v.State = state(cfg.Enabled)
	v.Data = Map(cfg)
	r.Exec("UPDATE records SET natural_key=$1 WHERE id=$2", r.Key(cfg.Project, cfg.Name), v.ID)
	v = r.Save(v, in.Revision)
	writeVersion(r, v, cfg, Text(in.Summary, 160), in.Rollback)
	resetTriggers(r, v.ID)
	r.Exec("UPDATE pipelines SET live=$1 WHERE id=$2", v.Revision, v.ID)
	return v
}
func resetTriggers(r *Request, id string) {
	var old string
	Must(r.Row("SELECT coalesce(trigger_authority->>'delegation_id','') FROM pipelines WHERE id=$1", id).Scan(&old))
	if IsID(old) {
		r.System("delegations/"+old+"/revoke", M{}, nil)
	}
	r.Exec("UPDATE pipelines SET trigger_authority=NULL,hook_enabled=false,next_trigger=NULL,blocked_reason=NULL WHERE id=$1", id)
}
func pipeline(r *Request) any {
	v := loadPipe(r, r.Resource, "read", false)
	v.Data["trigger"] = r.One("SELECT hook_enabled,next_trigger,blocked_reason,trigger_authority IS NOT NULL AS configured FROM pipelines WHERE id=$1", v.ID)
	v.Data["locked"] = running(r, v.ID)
	return v
}
func history(r *Request) any {
	v := loadPipe(r, r.Resource, "history", false)
	return r.List(r.Rows(`SELECT v.*,CASE WHEN v.version=p.live THEN 'active' ELSE 'historical' END AS state
  FROM versions v JOIN pipelines p ON p.id=v.id WHERE v.id=$1 ORDER BY v.version DESC`, v.ID))
}
func pipelines(r *Request) any {
	seq := r.ListRecords("pipeline")
	ok := listing(r, seq, func(v Record) string { return v.Group }, func(v Record) []p.Item {
		return viewItems(r, v, "read")
	})
	shown, ids := []Record{}, []string{}
	for i, v := range seq {
		if ok[i] {
			shown, ids = append(shown, v), append(ids, v.ID)
		}
	}
	// One query tells which of the shown pipelines cannot be changed.
	locked := busy(r, ids)
	for _, v := range shown {
		v.Data["locked"] = locked[v.ID]
	}
	return r.Paginate(shown)
}

// busy is which of the given pipelines have a build in flight or awaiting
// confirmation, read together.
func busy(r *Request, ids []string) map[string]bool {
	out := map[string]bool{}
	for _, row := range r.Rows("SELECT DISTINCT pipeline_id FROM builds WHERE state IN ('queued','waiting','running','unknown','cancelling','confirm') AND pipeline_id=ANY($1::text[])", ids) {
		out[Str(row, "pipeline_id")] = true
	}
	return out
}
func buildItems(r *Request, pipe Record, repo Record) []p.Item {
	items := append(viewItems(r, pipe, "build"), r.Item("project", "build", Str(pipe.Data, "project_id")))
	if connection := Str(repo.Data, "connection_id"); connection != "" {
		items = append(items, r.Item("connection", "use", connection))
	}
	return items
}
func configureTrigger(r *Request) any {
	var in struct {
		Reference string
		Enabled   bool
		Revision  int
	}
	input(r, &in)
	v := loadPipe(r, r.Resource, "manage", true)
	Check(!running(r, v.ID) && in.Revision == v.Revision, "版本变化或有在途构建")
	resetTriggers(r, v.ID)
	if !in.Enabled {
		r.ConfigureHook("pipeline", v.ID, "", "hmac")
		return nil
	}
	cfg, digest := current(r, v)
	repo := r.Get("repository", cfg.Repo, "read")
	Require(cfg.Recipe.Interval > 0 || len(cfg.Recipe.Events) > 0, "请先在运行配置中启用触发事件或定时周期")
	hook := len(cfg.Recipe.Events) > 0
	if hook {
		Require(strings.HasPrefix(in.Reference, "vault:"), "需要独立的密钥引用")
	} else {
		in.Reference = ""
	}
	r.ConfigureHook("pipeline", v.ID, in.Reference, "hmac")
	// An automatic run uses exactly the same permissions as the signed-in
	// maintainer who enabled this recipe. Permission loss invalidates all runs.
	a := r.Delegate(p.Manifest{Job: NewID(), Version: digest, Items: buildItems(r, v, repo), Triggers: true, TTL: 86400}, v.Group)
	r.Exec(`UPDATE pipelines SET hook_enabled=$1,trigger_authority=$2,
   next_trigger=CASE WHEN $3::int>0 THEN now()+make_interval(mins=>$3) END WHERE id=$4`, hook, a, cfg.Recipe.Interval, v.ID)
	return M{"hook_enabled": hook, "expires_at": Now().Add(24 * time.Hour), "path": "/hooks/delivery/git?pipeline=" + v.ID}
}
