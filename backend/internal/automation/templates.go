package automation

import (
	. "github.com/xuboboo/AIOps/backend/internal/automation/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
)

func block(r *Request) {
	r.Action = "policy.block"
	r.Kind = "policy"
	Fail(400, "blocked", "已拦截、未执行。输入超出核准的只读范围，请选择标准检查项")
}
func input(r *Request, out any) {
	defer func() {
		if v := recover(); v != nil {
			if ProblemFor(v).Status == 400 {
				block(r)
			}
			panic(v)
		}
	}()
	r.Bind(out)
}
func groupActions(r *Request, group string, items ...p.Item) {
	Permit(slices.Contains(r.Joint(items...).Groups, group))
}
func versions(r *Request, id string) []M {
	return r.Rows("SELECT * FROM scripts WHERE template_id=$1 ORDER BY version DESC", id)
}
func template(r *Request) any {
	v := r.Get("template", r.Resource, "read")
	v.Data["versions"] = versions(r, v.ID)
	return v
}
func edit(r *Request) any {
	var in struct {
		Group    string `json:"group_id"`
		Name     string
		Program  Program
		Revision int
	}
	input(r, &in)
	if !in.Program.Supports() {
		block(r)
	}
	var rec Record
	version := 1
	if r.Resource == "" {
		in.Name = Text(in.Name, 72)
		rec = r.Create("template", in.Name, in.Group, r.Key(in.Group, in.Name), "draft", M{"latest": 1, "active": 0})
	} else {
		rec = r.Get("template", r.Resource, "edit")
		groupActions(r, rec.Group, r.Item("template", "edit", rec.ID))
		Must(r.Row("SELECT coalesce(max(version),0)+1 FROM scripts WHERE template_id=$1", rec.ID).Scan(&version))
		rec.Data["latest"] = version
		rec = r.Save(rec, in.Revision)
	}
	r.Exec("INSERT INTO scripts(template_id,version,digest,author,program) VALUES($1,$2,$3,$4,$5)", rec.ID, version, Digest(JSON(in.Program)), r.Subject, in.Program)
	return rec
}
func reviewScript(r *Request) any {
	var in struct {
		Version, Revision int
		Decision, Digest  string
	}
	input(r, &in)
	action := "review"
	if in.Decision == "disable" {
		action = "disable"
	}
	v := r.Get("template", r.Resource, action)
	groupActions(r, v.Group, r.Item("template", action, v.ID))
	Require(OneOf(in.Decision, "accepted", "rejected", "disable"), "审核决定无效")
	script := r.One("SELECT * FROM scripts WHERE template_id=$1 AND version=$2 FOR UPDATE", v.ID, in.Version)
	program := As[Program](script["program"])
	if !program.Supports() {
		block(r)
	}
	Check(in.Digest == script["digest"] && in.Digest == Digest(JSON(program)), "脚本摘要已改变")
	if in.Decision == "disable" {
		Check(r.Exec("UPDATE scripts SET enabled=false WHERE template_id=$1 AND version=$2 AND enabled", v.ID, in.Version) > 0, "脚本尚未启用")
		if v.Data["active"] == float64(in.Version) {
			v.State = "disabled"
			v.Data["active"] = 0
		}
	} else {
		Permit(script["author"] != r.Subject)
		Check(r.Exec("UPDATE scripts SET review=$3,reviewer=$4,reviewed_at=now(),enabled=$3='accepted' WHERE template_id=$1 AND version=$2 AND review='pending'", v.ID, in.Version, in.Decision, r.Subject) > 0, "该版本已审核")
		if in.Decision == "accepted" {
			v.State = "active"
			v.Data["active"] = in.Version
			v.Data["risk"] = program.Risk
			v.Data["engine"] = program.Engine
		}
	}
	return r.Save(v, in.Revision)
}
func frozen(r *Request, template string, version int) (Program, string) {
	v := r.Fetch("template", template, false)
	Check(v.State == "active", "模板未启用")
	row := r.One("SELECT program,digest,enabled,review FROM scripts WHERE template_id=$1 AND version=$2", template, version)
	Check(row["enabled"] == true && row["review"] == "accepted", "脚本版本未通过审核或已停用")
	prog := As[Program](row["program"])
	if !prog.Supports() || row["digest"] != Digest(JSON(prog)) {
		block(r)
	}
	return prog, Str(row, "digest")
}
func Configure(s *Server) {
	s.EnableNotifications()
	s.API("GET", "templates", "template.list", func(r *Request) any { return r.Paginate(r.ListRecords("template")) })
	s.API("GET", "templates/{id}", "template.read", template)
	s.API("POST", "templates", "template.create", edit)
	s.API("POST", "templates/{id}/versions", "template.edit", edit)
	s.API("POST", "templates/{id}/review", "template.review", reviewScript)
	s.API("POST", "preview", "job.preview", preview)
	s.API("POST", "jobs", "job.submit", submit)
	s.API("GET", "jobs", "job.list", listJobs)
	s.API("GET", "jobs/{id}", "job.read", detail)
	s.API("GET", "jobs/{id}/analysis", "job.summary", jobSummary)
	s.API("POST", "jobs/{id}/approval", "job.approve", approve)
	s.API("POST", "jobs/{id}/cancel", "job.cancel", cancel)
	s.Service("POST", "execution/start", "worker.start", start)
	s.Service("POST", "execution/step", "worker.step", step)
	s.Service("POST", "execution/record", "worker.record", record)
	s.Service("POST", "execution/finish", "worker.finish", finish)
	autonomyRoutes(s)
	go reconcile(s)
}
