package delivery

import (
	. "github.com/xuboboo/AIOps/backend/internal/delivery/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
)

func otaProjectTokens(r *Request) any {
	v := project(r, "manage")
	return M{"items": r.Rows(`SELECT id,name,created_by,created_at,expires_at,revoked_at,last_used_at
   FROM ota_project_tokens WHERE project_id=$1 ORDER BY created_at DESC`, v.ID)}
}

func otaProjectTokenCreate(r *Request) any {
	var in struct {
		Name string
		Days int
	}
	input(r, &in)
	v := project(r, "manage")
	name := Text(in.Name, 80)
	Require(in.Days >= 1 && in.Days <= 365, "令牌有效期需在 1 到 365 天内")
	id, token := NewID(), Secret()
	r.Exec(`INSERT INTO ota_project_tokens(id,project_id,name,hash,created_by,expires_at)
   VALUES($1,$2,$3,$4,$5,$6)`, id, v.ID, name, Hash(token), r.Subject, Now().AddDate(0, 0, in.Days))
	r.Status = 201
	return M{"id": id, "name": name, "token": token, "expires_at": Now().AddDate(0, 0, in.Days)}
}

func otaProjectTokenRevoke(r *Request) any {
	v := project(r, "manage")
	Visible(r.Exec(`UPDATE ota_project_tokens SET revoked_at=clock_timestamp() WHERE id=$1 AND project_id=$2 AND revoked_at IS NULL`,
		r.Param("token"), v.ID) > 0)
	return nil
}

// otaProjectCredential accepts only a project-scoped automation token and the
// matching stable project query. The same response is returned for an unknown
// project and a token bound to a different project.
func otaProjectCredential(r *Request) (Record, M) {
	Permit(r.Peer == "gateway")
	token := r.Bearer()
	rows := r.Rows(`SELECT t.id,t.project_id,t.name,t.created_by,t.expires_at FROM ota_project_tokens t
   WHERE t.hash=$1 AND t.revoked_at IS NULL AND t.expires_at>now()`, Hash(token))
	id := r.Query("project")
	if len(rows) == 0 || token == "" || !IsID(id) || Str(rows[0], "project_id") != id {
		Fail(401, "ota.project.token", "OTA 项目接口令牌无效、已过期或项目不匹配")
	}
	proj := r.Fetch("ota", id, false)
	Check(proj.State == "active", "OTA 项目已停用")
	r.Exec("UPDATE ota_project_tokens SET last_used_at=clock_timestamp() WHERE id=$1", Str(rows[0], "id"))
	r.Subject = "ota-token:" + Str(rows[0], "id")
	return proj, rows[0]
}

func otaProjectPackages(r *Request) any {
	v, _ := otaProjectCredential(r)
	return M{"items": r.Rows(`SELECT id,project_id,version,digest,state,manifest,created_at,created_by,
   frozen_at,published_at,stopped_at,seq FROM packages WHERE project_id=$1 ORDER BY created_at DESC`, v.ID)}
}

// externalFiles verifies frozen artifact references without asking the
// platform about a human subject. The project token is the authority here, so
// every artifact still has to belong to this OTA project's group.
func externalFiles(r *Request, project Record, f frozen) {
	for _, entry := range f.Items {
		a := artifact(r, entry.Artifact, false)
		Check(entry.Digest == a["digest"] && entry.Bytes == a["bytes"] && entry.OCI == a["manifest"], "制品清单不一致")
		owner := r.Fetch("project", Str(a, "project_id"), false)
		Check(owner.Group == project.Group, "制品不属于此 OTA 项目组")
		verifyArtifact(r, a)
	}
}

func otaProjectPackageCreate(r *Request) any {
	v, _ := otaProjectCredential(r)
	var in struct {
		criteria
		Items []part `json:"items"`
	}
	r.Bind(&in)
	Check(v.State == "active", "OTA 项目已停用")
	source := Str(v.Data, "artifact_project_id")
	Check(source != "", "OTA 项目尚未绑定代码项目，不能通过项目接口创建版本")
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
		d := r.Fetch("terminal", id, false)
		Permit(d.Group == v.Group && d.Data["project_id"] == v.ID && slices.Contains(in.Customers, Str(d.Data, "customer")) &&
			d.Data["family"] == in.Family && d.Data["arch"] == in.Arch && d.Data["platform"] == in.Platform)
	}
	f := frozen{criteria: in.criteria}
	seen := map[string]bool{}
	for _, row := range in.Items {
		Require(Label.MatchString(row.Component) && Label.MatchString(row.Version) && !seen[row.Component], "组件名、版本不合法或重复")
		seen[row.Component] = true
		a := artifact(r, row.Artifact, true)
		Check(Str(a, "project_id") == source, "制品不属于该 OTA 项目绑定的代码项目")
		owner := r.Fetch("project", source, false)
		Permit(owner.Group == v.Group)
		f.Items = append(f.Items, frozenItem{row, Str(a, "name"), Str(a, "kind"), a["bytes"].(int64), Str(a, "digest"), Str(a, "manifest")})
	}
	externalFiles(r, v, f)
	id := NewID()
	r.Exec(`INSERT INTO packages(id,project_id,version,manifest,digest,created_by) VALUES($1,$2,$3,$4,$5,$6)`,
		id, v.ID, f.Version, f, Digest(JSON(f)), r.Subject)
	for _, item := range f.Items {
		r.Exec("INSERT INTO package_items VALUES($1,$2)", id, item.Artifact)
	}
	r.Status = 201
	return M{"id": id, "digest": Digest(JSON(f)), "state": "draft"}
}

func otaProjectTransition(r *Request) any {
	v, _ := otaProjectCredential(r)
	var in struct {
		Package string `json:"package_id"`
		State   string `json:"state"`
		Digest  string `json:"digest"`
	}
	r.Bind(&in)
	Require(IsID(in.Package) && OneOf(in.State, "verifying", "frozen", "published", "stopped"), "目标版本状态不合法")
	row := r.One("SELECT * FROM packages WHERE id=$1 AND project_id=$2 FOR UPDATE", in.Package, v.ID)
	Check(in.Digest == row["digest"] && map[string]string{"draft": "verifying", "verifying": "frozen", "frozen": "published", "published": "stopped"}[Str(row, "state")] == in.State, "清单摘要或状态不匹配")
	if in.State != "stopped" {
		Check(v.State == "active", "项目已停用")
		externalFiles(r, v, frozenPlan(row))
	}
	r.Exec(`UPDATE packages SET state=$2,
   frozen_at=CASE WHEN $2='frozen' THEN now() ELSE frozen_at END,
   published_at=CASE WHEN $2='published' THEN now() ELSE published_at END,
   seq=CASE WHEN $2='published' THEN nextval('publication_serial') ELSE seq END,
   stopped_at=CASE WHEN $2='stopped' THEN now() ELSE stopped_at END WHERE id=$1`, row["id"], in.State)
	logActivity(r, v.ID, "", "", "version", in.State+"-"+Str(row, "version"))
	return M{"id": row["id"], "state": in.State}
}

func otaProjectReports(r *Request) any {
	v, _ := otaProjectCredential(r)
	return M{"items": r.Rows(`SELECT u.id,u.terminal_id,u.package_id,p.version,u.attempt,u.status,u.result_at,
   u.reported_version,u.reason,u.last_step,u.current_version FROM upgrades u JOIN packages p ON p.id=u.package_id
   WHERE u.project_id=$1 ORDER BY u.started_at DESC LIMIT 500`, v.ID)}
}
