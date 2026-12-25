package delivery

import (
	. "github.com/xuboboo/AIOps/backend/internal/delivery/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"strconv"
	"time"
)

type terminalRequest struct {
	Operation string `json:"operation"`
	Terminal  string `json:"terminal_id"`
	Customer  string `json:"customer"`
	Family    string `json:"family"`
	Platform  string `json:"platform"`
	Arch      string `json:"arch"`
	Current   string `json:"current"`
	Task      string `json:"task_id"`
	Artifact  string `json:"artifact_id"`
	Ticket    string `json:"ticket"`
	Result    string `json:"result"`
	Actual    string `json:"actual"`
	Code      string `json:"code"`
	Step      int    `json:"step"`
}

func external(r *Request) any {
	Permit(r.Peer == "gateway" && r.Bearer() != "")
	var v terminalRequest
	r.Bind(&v)
	id := r.Query("project")
	Require(IsID(id) && IsID(v.Terminal) && len(r.R.URL.Query()) == 1 && len(r.R.URL.Query()["project"]) == 1 &&
		OneOf(v.Operation, "check", "manifest", "authorize", "download", "report"), "项目、终端或操作不合法")
	vld := r.Fetch("ota", id, false)
	op := v.Operation
	if op == "authorize" {
		op = "download"
	}
	item := r.Item("terminal", op, v.Terminal)
	var decision p.Decision
	r.Platform("access/verify", p.Access{Group: vld.Group, Token: &item}, &decision)
	Permit(decision.Allow && decision.Group == vld.Group && decision.Subject != "")
	r.Resource = v.Terminal
	r.Action = "terminal." + op
	// Project state and device scope are read inside the same transaction as
	// consumption of a grant or result, serialized against revocation.
	Permit(r.Exists("SELECT 1 FROM records WHERE id=$1 AND state='active' AND kind='ota' FOR SHARE", id))
	device := r.One(`SELECT d.* FROM devices d JOIN records t ON d.id=t.id WHERE d.id=$1 AND d.project_id=$2 AND
 t.state='active' AND t.group_id=$3 FOR UPDATE OF d`, v.Terminal, id, vld.Group)
	Permit(device["customer"] == v.Customer)
	var response M
	switch v.Operation {
	case "check":
		Require(Label.MatchString(v.Current), "缺少当前版本")
		Permit(v.Platform == device["platform"] && v.Arch == device["arch"] && v.Family == device["family"])
		response = match(r, device, v)
		v.Task = Str(response, "task_id")
		r.Exec("UPDATE devices SET last_checked=now(),target=nullif($1,'') WHERE id=$2", Str(response, "version"), v.Terminal)
	case "report":
		response = report(r, id, device, v)
	default:
		response = packageAccess(r, id, device, v)
	}
	logActivity(r, id, v.Terminal, v.Task, v.Operation, Str(response, "status"))
	if v.Operation == "report" || v.Operation == "check" {
		contact(r, vld, device)
	}
	return response
}

func eligible(f frozen, d M, current string) bool {
	if d["family"] != f.Family || d["platform"] != f.Platform || d["arch"] != f.Arch || !slices.Contains(f.Customers, Str(d, "customer")) ||
		len(f.Terminals) > 0 && !slices.Contains(f.Terminals, Str(d, "id")) || f.Opens.After(Now()) ||
		len(f.From) > 0 && !slices.Contains(f.From, current) {
		return false
	}
	n, _ := strconv.ParseUint(Hash(Str(d, "id") + ":" + f.Version)[:8], 16, 32)
	return n%100 < uint64(f.Percent)
}
func match(r *Request, d M, v terminalRequest) M {
	var needs string
	for _, row := range r.Rows(`SELECT * FROM packages WHERE project_id=$1 AND state='published' AND seq>$2 ORDER BY seq DESC`, d["project_id"], d["latest"]) {
		f := frozenPlan(row)
		if !eligible(f, d, v.Current) {
			continue
		}
		if f.Version == v.Current {
			break
		}
		if f.Requires != "" && v.Current != f.Requires {
			if needs == "" {
				needs = f.Requires
			}
			continue
		}
		tasks := r.Rows("SELECT id,attempt,status FROM upgrades WHERE terminal_id=$1 AND package_id=$2 ORDER BY attempt DESC LIMIT 1", v.Terminal, row["id"])
		attempt := 1
		id := ""
		if len(tasks) > 0 {
			prev := tasks[0]
			if prev["status"] == "failed" {
				attempt = int(prev["attempt"].(int32)) + 1
			} else {
				id = Str(prev, "id")
			}
		}
		if id == "" {
			id = NewID()
			r.Exec(`INSERT INTO upgrades(id,project_id,terminal_id,package_id,attempt,current_version) VALUES($1,$2,$3,$4,$5,$6)`, id, d["project_id"], v.Terminal, row["id"], attempt, v.Current)
		}
		return M{"status": "available", "task_id": id, "version": f.Version, "mandatory": f.Mandatory, "notes": f.Notes}
	}
	if needs != "" {
		return M{"status": "prerequisite", "requires": needs}
	}
	return M{"status": "none"}
}
func task(r *Request, id string, v terminalRequest) M {
	Require(IsID(v.Task), "必须指定更新任务")
	return r.One(`SELECT p.*,u.status,u.result_digest,u.current_version,u.last_step,u.attempt FROM upgrades u JOIN packages p ON p.id=u.package_id
 WHERE u.project_id=$1 AND u.terminal_id=$2 AND u.id=$3 FOR UPDATE OF u`, id, v.Terminal, v.Task)
}
func packageAccess(r *Request, id string, d M, v terminalRequest) M {
	row := task(r, id, v)
	Permit(r.Exists("SELECT 1 FROM packages WHERE id=$1 AND project_id=$2 AND state='published' FOR SHARE", row["id"], id))
	f := frozenPlan(row)
	Check(row["state"] == "published" && row["result_digest"] == nil && d["latest"].(int64) < row["seq"].(int64) && eligible(f, d, Str(row, "current_version")), "分发已停止、更新已结束或不在授权范围")
	if v.Operation == "manifest" {
		// Never expose customer lists, rollout targets or storage locators.
		visible := M{"version": f.Version, "items": f.Items, "notes": f.Notes, "mandatory": f.Mandatory, "family": f.Family, "platform": f.Platform, "arch": f.Arch}
		return M{"status": "available", "manifest": visible, "sha256": Digest(JSON(visible)), "signature": nil}
	}
	for _, entry := range f.Items {
		if v.Artifact != entry.Artifact {
			continue
		}
		a := artifact(r, v.Artifact, false)
		Check(entry.Digest == a["digest"] && entry.Bytes == a["bytes"], "冻结摘要不匹配")
		if v.Operation == "authorize" {
			token := Secret()
			expires := Now().Add(90 * time.Second)
			r.Exec("INSERT INTO download_grants(hash,task_id,artifact_id,expires_at) VALUES($1,$2,$3,$4)", Hash(token), v.Task, v.Artifact, expires)
			return M{"status": "authorized", "ticket": token, "expires_at": expires}
		}
		Permit(v.Ticket != "" && r.Exec(`UPDATE download_grants SET downloaded_at=clock_timestamp() WHERE hash=$1 AND task_id=$2
   AND artifact_id=$3 AND expires_at>clock_timestamp() AND downloaded_at IS NULL`, Hash(v.Ticket), v.Task, v.Artifact) > 0)
		return M{"status": "downloaded", "bytes": verifyArtifact(r, a), "sha256": entry.Digest}
	}
	Fail(403, "artifact", "制品不属于授权清单")
	return nil
}
func report(r *Request, id string, d M, v terminalRequest) M {
	row := task(r, id, v)
	Require(OneOf(v.Result, "progress", "failed", "succeeded") && v.Step > 0 && Label.MatchString(v.Actual) &&
		OneOf(v.Code, "", "download", "checksum", "install", "incompatible", "rollback", "other") && (v.Result == "failed") == (v.Code != ""), "上报状态、步骤或错误码无效")
	sum := Digest(JSON(v))
	if row["result_digest"] != nil {
		Check(row["result_digest"] == sum, "已结束的任务不可被覆盖")
		return M{"status": "duplicate"}
	}
	if v.Step <= int(row["last_step"].(int32)) {
		return M{"status": "superseded"}
	}
	if v.Result == "progress" {
		r.Exec("UPDATE upgrades SET last_step=$1 WHERE id=$2", v.Step, v.Task)
		return M{"status": "progress"}
	}
	status := v.Result
	if v.Result == "succeeded" {
		Check(v.Actual == row["version"], "实际版本和目标版本不同")
		Check(!r.Exists(`SELECT 1 FROM package_items p WHERE package_id=$1 AND NOT EXISTS
  (SELECT 1 FROM download_grants g WHERE g.task_id=$2 AND g.artifact_id=p.artifact_id AND g.downloaded_at IS NOT NULL)`, row["id"], v.Task), "清单下载不完整")
		if r.Exec("UPDATE devices SET confirmed=$1,latest=$2 WHERE id=$3 AND latest<$2", v.Actual, row["seq"], v.Terminal) == 0 {
			status = "late"
		}
	}
	r.Exec(`UPDATE upgrades SET last_step=$1,status=$2,result_at=clock_timestamp(),result_digest=$3,reason=$4,reported_version=$5 WHERE id=$6`, v.Step, status, sum, v.Code, v.Actual, v.Task)
	return M{"status": status}
}
func logActivity(r *Request, projectID, deviceID, taskID, op, outcome string) {
	r.Exec(`INSERT INTO device_activity(project_id,terminal_id,task_id,request_id,operation,outcome)
 VALUES($1,nullif($2,''),nullif($3,''),$4,$5,$6)`, projectID, deviceID, taskID, r.ID, op, outcome)
}
func reports(r *Request) any {
	v := project(r, "reports")
	rows := r.Rows(`SELECT u.id,u.terminal_id,t.name,d.customer,d.confirmed,p.version,u.attempt,u.started_at,u.status,u.last_step,u.result_at,u.reported_version,u.reason,
  (SELECT max(g.downloaded_at) FROM download_grants g WHERE g.task_id=u.id) downloaded_at
  FROM upgrades u JOIN records t ON u.terminal_id=t.id JOIN devices d ON d.id=t.id JOIN packages p ON p.id=u.package_id
  WHERE u.project_id=$1 AND ($2='' OR d.customer=$2) AND ($3='' OR p.version=$3) AND ($4='' OR u.status=$4)
  AND ($5='' OR u.terminal_id=$5) ORDER BY u.started_at DESC`, v.ID, r.Query("customer"), r.Query("version"), r.Query("state"), r.Query("terminal"))
	return filterTerminals(r, v, rows)
}
func activity(r *Request) any {
	v := project(r, "reports")
	return filterTerminals(r, v, r.Rows("SELECT * FROM device_activity WHERE project_id=$1 ORDER BY at DESC", v.ID))
}
func filterTerminals(r *Request, v Record, rows []M) M {
	// An activity without a terminal belongs to the project itself and is
	// always shown; each terminal is judged once for all of its rows.
	ok := listing(r, rows, func(M) string { return v.Group }, func(row M) []p.Item {
		if id := Str(row, "terminal_id"); id != "" {
			return []p.Item{r.Item("terminal", "read", id)}
		}
		return nil
	})
	out := []M{}
	for i, row := range rows {
		if ok[i] {
			out = append(out, row)
		}
	}
	return r.List(out)
}
