package delivery

import (
	. "github.com/xuboboo/AIOps/backend/internal/delivery/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"time"
)

func otaRoutes(s *Server) {
	s.Browse("ota", "ota", projectInfo)
	s.API("POST", "ota", "ota.create", addProject)
	s.API("PUT", "ota/{id}", "ota.edit", changeProject)
	s.API("PUT", "ota/{id}/timeout", "ota.manage", timeoutPolicy)
	s.API("POST", "ota/{id}/terminals", "terminal.create", register)
	s.API("GET", "ota/{id}/terminals", "terminal.list", terminals)
	s.API("PUT", "terminals/{id}", "terminal.manage", terminalState)
	s.API("GET", "ota/{id}/packages", "ota.versions", packages)
	s.API("POST", "ota/{id}/packages", "ota.edit", newVersion)
	s.API("POST", "ota/{id}/packages/{package}", "ota.publish", transition)
	s.API("GET", "ota/{id}/reports", "ota.reports", reports)
	s.API("GET", "ota/{id}/activity", "ota.activity", activity)
	s.API("GET", "ota/{id}/tokens", "ota.manage", otaProjectTokens)
	s.API("POST", "ota/{id}/tokens", "ota.manage", otaProjectTokenCreate)
	s.API("DELETE", "ota/{id}/tokens/{token}", "ota.manage", otaProjectTokenRevoke)
	s.Callback("POST /hooks/delivery/ota", "terminal.access", external)
	s.Callback("GET /hooks/delivery/ota-project/packages", "ota.project.packages", otaProjectPackages)
	s.Callback("POST /hooks/delivery/ota-project/packages", "ota.project.packages.create", otaProjectPackageCreate)
	s.Callback("POST /hooks/delivery/ota-project/transition", "ota.project.package.transition", otaProjectTransition)
	s.Callback("GET /hooks/delivery/ota-project/reports", "ota.project.reports", otaProjectReports)
}
func projectInfo(r *Request, v Record) Record {
	v.Data["path"] = "/hooks/delivery/ota?project=" + v.ID
	v.Data["automation_path"] = "/hooks/delivery/ota-project/packages?project=" + v.ID
	v.Data["transition_path"] = "/hooks/delivery/ota-project/transition?project=" + v.ID
	v.Data["reports_path"] = "/hooks/delivery/ota-project/reports?project=" + v.ID
	v.Data["timeout"] = r.One("SELECT threshold_seconds,rule_id,policy_at FROM distribution WHERE id=$1", v.ID)
	return v
}
func addProject(r *Request) any {
	var v struct {
		Name, Environment string
		Group             string `json:"group_id"`
		ArtifactProject   string `json:"artifact_project_id"`
	}
	input(r, &v)
	Require(OneOf(v.Environment, "测试", "生产"), "需要区分测试或正式目标")
	name := Text(v.Name, 96)
	data := M{"environment": v.Environment}
	if v.ArtifactProject != "" {
		project := r.Fetch("project", v.ArtifactProject, false)
		Permit(project.Group == v.Group)
		data["artifact_project_id"] = project.ID
	}
	rec := r.Create("ota", name, v.Group, r.Key(v.Group, name), "active", data)
	r.Exec("INSERT INTO distribution(id) VALUES($1)", rec.ID)
	return projectInfo(r, rec)
}
func project(r *Request, op string) Record {
	rec := r.Get("ota", r.Resource, op)
	if op != "read" {
		same(r, rec.Group, r.Item("ota", "read", rec.ID), r.Item("ota", op, rec.ID))
	}
	return rec
}
func changeProject(r *Request) any {
	var in struct {
		Revision int
		Name     string
		Enabled  bool
	}
	input(r, &in)
	v := project(r, "manage")
	v.Name = Text(in.Name, 96)
	if v.State != "active" && in.Enabled {
		r.Exec("UPDATE distribution SET enabled_since=now() WHERE id=$1", v.ID)
	}
	v.State = state(in.Enabled)
	if !in.Enabled {
		r.Exec(`UPDATE download_grants SET expires_at=now() WHERE expires_at>now() AND task_id IN
     (SELECT id FROM upgrades WHERE project_id=$1)`, v.ID)
	}
	r.Exec("UPDATE records SET natural_key=$1 WHERE id=$2", r.Key(v.Group, v.Name), v.ID)
	return projectInfo(r, r.Save(v, in.Revision))
}
func register(r *Request) any {
	var in struct {
		Name, Customer, Family, Platform, Arch, Current string
		Label                                           string `json:"customer_name"`
	}
	input(r, &in)
	v := project(r, "manage")
	Check(v.State == "active", "项目已停用")
	Require(Label.MatchString(in.Name) && Label.MatchString(in.Customer) && Label.MatchString(in.Platform) && Label.MatchString(in.Arch) && Label.MatchString(in.Current) &&
		OneOf(in.Family, "firmware", "private", "desktop", "mobile"), "终端、客户编号、类型、系统、架构或版本不合法")
	other := r.Rows("SELECT data->>'customer_name' AS label FROM records WHERE kind='terminal' AND data->>'project_id'=$1 AND data->>'customer'=$2 LIMIT 1", v.ID, in.Customer)
	label := Text(in.Label, 100)
	Check(len(other) == 0 || other[0]["label"] == label, "客户编号对应名称不一致")
	rec := r.Create("terminal", in.Name, v.Group, r.Key(v.ID, in.Name), "active", M{"project_id": v.ID, "customer": in.Customer, "customer_name": label, "family": in.Family, "platform": in.Platform, "arch": in.Arch})
	r.Exec("INSERT INTO devices(id,project_id,customer,family,platform,arch,confirmed) VALUES($1,$2,$3,$4,$5,$6,$7)", rec.ID, v.ID, in.Customer, in.Family, in.Platform, in.Arch, in.Current)
	return rec
}
func terminalState(r *Request) any {
	var in struct {
		Enabled  bool
		Revision int
	}
	input(r, &in)
	device := r.Fetch("terminal", r.Resource, false)
	pro := r.Get("ota", Str(device.Data, "project_id"), "manage")
	same(r, pro.Group, r.Item("terminal", "manage", device.ID), r.Item("ota", "manage", pro.ID))
	if device.State != "active" && in.Enabled {
		r.Exec("UPDATE devices SET enabled_since=now() WHERE id=$1", device.ID)
	}
	device.State = state(in.Enabled)
	if !in.Enabled {
		r.Exec("UPDATE download_grants SET expires_at=now() WHERE expires_at>now() AND task_id IN (SELECT id FROM upgrades WHERE terminal_id=$1)", device.ID)
	}
	return r.Save(device, in.Revision)
}
func terminals(r *Request) any {
	v := project(r, "read")
	records := r.Filter(r.Candidates([]string{"terminal"}, `data->>'project_id'=$2 AND ($3='' OR data->>'customer'=$3) AND strpos(lower(name),lower($4))>0`, v.ID, r.Query("customer"), r.Query("q")), "read")
	for i, rec := range records {
		data := r.One(`SELECT confirmed,last_contact,last_checked,target,round_start FROM devices WHERE id=$1`, rec.ID)
		records[i].Data["ledger"] = data
	}
	return r.Paginate(records)
}

type part struct {
	Artifact  string `json:"artifact_id"`
	Component string `json:"component"`
	Version   string `json:"version"`
}
type frozenItem struct {
	part
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Bytes  int64  `json:"bytes"`
	Digest string `json:"sha256"`
	OCI    string `json:"oci_manifest,omitempty"`
}
type criteria struct {
	Version   string    `json:"version"`
	Notes     string    `json:"notes"`
	Family    string    `json:"family"`
	Platform  string    `json:"platform"`
	Arch      string    `json:"arch"`
	Customers []string  `json:"customers"`
	Terminals []string  `json:"terminals"`
	From      []string  `json:"from"`
	Requires  string    `json:"requires"`
	Mandatory bool      `json:"mandatory"`
	Opens     time.Time `json:"opens"`
	Percent   int       `json:"percent"`
}
type frozen struct {
	criteria
	Items []frozenItem `json:"items"`
}

func validateFiles(r *Request, v Record, manifest frozen) {
	for _, entry := range manifest.Items {
		a := artifact(r, entry.Artifact, false)
		same(r, v.Group, r.Item("project", "read", Str(a, "project_id")), r.Item("project", "use", Str(a, "project_id")))
		Check(entry.Digest == a["digest"] && entry.Bytes == a["bytes"] && entry.OCI == a["manifest"], "制品清单不一致")
		verifyArtifact(r, a)
	}
}
func newVersion(r *Request) any {
	var in struct {
		criteria
		Items []part `json:"items"`
	}
	input(r, &in)
	v := project(r, "edit")
	Check(v.State == "active", "项目已停用")
	Require(Label.MatchString(in.Version) && Label.MatchString(in.Platform) && Label.MatchString(in.Arch) && OneOf(in.Family, "firmware", "private", "desktop", "mobile") &&
		len(in.Items) > 0 && len(in.Items) <= 16 && len(in.From) <= 30 && len(in.Customers) > 0 && len(in.Customers) <= 100 &&
		len(in.Terminals) <= 500 && in.Percent > 0 && in.Percent <= 100 && (in.Requires == "" || Label.MatchString(in.Requires)), "须指定产品、平台、架构、客户、范围与制品")
	in.Notes = Paragraph(in.Notes, 1600)
	for _, ver := range in.From {
		Require(Label.MatchString(ver), "适用版本不合法")
	}
	for _, cust := range in.Customers {
		Require(Label.MatchString(cust) && r.Exists("SELECT 1 FROM devices WHERE project_id=$1 AND customer=$2", v.ID, cust), "客户不在项目范围")
	}
	for _, id := range in.Terminals {
		d := r.Get("terminal", id, "read")
		Permit(d.Group == v.Group && d.Data["project_id"] == v.ID && slices.Contains(in.Customers, Str(d.Data, "customer")) && d.Data["family"] == in.Family && d.Data["arch"] == in.Arch && d.Data["platform"] == in.Platform)
	}
	f := frozen{criteria: in.criteria}
	seen := map[string]bool{}
	for _, row := range in.Items {
		Require(Label.MatchString(row.Component) && Label.MatchString(row.Version) && !seen[row.Component], "组件名、版本不合法或重复")
		seen[row.Component] = true
		a := artifact(r, row.Artifact, true)
		project := r.Get("project", Str(a, "project_id"), "use")
		Permit(project.Group == v.Group)
		if bound := Str(v.Data, "artifact_project_id"); bound != "" {
			Check(Str(a, "project_id") == bound, "制品不属于该 OTA 项目绑定的代码项目")
		}
		f.Items = append(f.Items, frozenItem{row, Str(a, "name"), Str(a, "kind"), a["bytes"].(int64), Str(a, "digest"), Str(a, "manifest")})
	}
	validateFiles(r, v, f)
	sum := Digest(JSON(f))
	id := NewID()
	r.Exec(`INSERT INTO packages(id,project_id,version,manifest,digest,created_by) VALUES($1,$2,$3,$4,$5,$6)`, id, v.ID, f.Version, f, sum, r.Subject)
	for _, item := range f.Items {
		r.Exec("INSERT INTO package_items VALUES($1,$2)", id, item.Artifact)
	}
	r.Status = 201
	return M{"id": id, "digest": sum, "state": "draft"}
}
func frozenPlan(row M) frozen {
	f := As[frozen](row["manifest"])
	Check(f.Version == row["version"] && Digest(JSON(f)) == row["digest"], "冻结清单不一致")
	return f
}
func transition(r *Request) any {
	var in struct{ State, Digest string }
	input(r, &in)
	op := "publish"
	if in.State == "verifying" {
		op = "edit"
	}
	v := project(r, op)
	id := r.Param("package")
	row := r.One("SELECT * FROM packages WHERE id=$1 AND project_id=$2 FOR UPDATE", id, v.ID)
	Check(in.Digest == row["digest"] && map[string]string{"draft": "verifying", "verifying": "frozen", "frozen": "published", "published": "stopped"}[Str(row, "state")] == in.State && in.State != "", "清单摘要或状态不匹配")
	if in.State != "stopped" {
		Check(v.State == "active", "项目已停用")
		validateFiles(r, v, frozenPlan(row))
	}
	r.Exec(`UPDATE packages SET state=$2,
  frozen_at=CASE WHEN $2='frozen' THEN now() ELSE frozen_at END,
  published_at=CASE WHEN $2='published' THEN now() ELSE published_at END,
  seq=CASE WHEN $2='published' THEN nextval('publication_serial') ELSE seq END,
  stopped_at=CASE WHEN $2='stopped' THEN now() ELSE stopped_at END WHERE id=$1`, id, in.State)
	logActivity(r, v.ID, "", "", "version", in.State+"-"+Str(row, "version"))
	return M{"id": id, "state": in.State}
}
func packages(r *Request) any {
	v := project(r, "read")
	return r.List(r.Rows("SELECT * FROM packages WHERE project_id=$1 ORDER BY created_at DESC", v.ID))
}
