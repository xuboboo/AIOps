package bastion

import (
	. "github.com/xuboboo/AIOps/backend/internal/bastion/protocol"
	"github.com/xuboboo/AIOps/backend/pkg/controlledssh"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"strconv"
)

func before(r *Request) any {
	var req Operation
	r.Bind(&req)
	row := lease(r, req.Lease)
	Permit(row["state"] == "active")
	work := live(r, row)
	count := r.One("SELECT count(*) n FROM operations WHERE session_id=$1", r.Resource)["n"].(int64)
	Check(count < 512, "会话操作已达上限")
	id := NewID()
	permitted := Allowed(work.Mode, req.Kind, req.Name, work.Operations)
	if permitted && work.Mode == "ssh" {
		_, permitted = SafePath(work.FileRoot, req.Name)
	}
	if !permitted {
		kind := "blocked"
		if OneOf(req.Kind, "command", "upload", "download", "list") {
			kind = req.Kind
		}
		// Do not preserve arbitrary rejected input or file names, even in a cast.
		r.Exec(`INSERT INTO operations(id,session_id,kind,label,risk,status,ended_at,request_id)
     VALUES($1,$2,$3,'redacted','high','denied',clock_timestamp(),$4)`, id, r.Resource, kind, r.ID)
		r.Action = "operation.block"
		r.Emit("audit", "operation.denied", r.Resource, M{"action": "operation.denied", "receipt": "", "result": "denied", "resource": M{"type": "session", "id": r.Resource}, "diff": M{}})
		return Verdict{ID: id}
	}
	r.Exec("INSERT INTO operations(id,session_id,kind,label,status,request_id) VALUES($1,$2,$3,$4,'pending',$5)", id, r.Resource, req.Kind, req.Name, r.ID)
	r.Exec("UPDATE sessions SET last_activity=clock_timestamp() WHERE id=$1", r.Resource)
	return Verdict{ID: id, Allow: true}
}
func validValue(label string, v *controlledssh.Reading) bool {
	if v == nil || v.Check != label || v.Value < 0 {
		return false
	}
	switch label {
	case "health":
		return v.Value == 1 && v.Unit == "ok"
	case "space":
		return v.Value <= 100 && v.Unit == "%"
	case "uptime":
		return v.Value <= 3155760000 && v.Unit == "s"
	}
	return false
}
func after(r *Request) any {
	var req Result
	r.Bind(&req)
	row := lease(r, req.Lease)
	Permit(row["state"] == "active")
	work := live(r, row)
	item := r.One("SELECT kind,label FROM operations WHERE session_id=$1 AND id=$2 AND status='pending' FOR UPDATE", r.Resource, req.ID)
	Require(OneOf(req.Code, "", "connection", "unknown", "check_failed", "timeout", "stopped", "invalid_result", "file", "policy"), "结果未知")
	status := "succeeded"
	output := req.Code
	if req.Code != "" {
		status = "failed"
		if req.Code == "unknown" || req.Code == "timeout" {
			status = "unknown"
		}
		if req.Code == "policy" {
			status = "denied"
		}
	} else {
		switch item["kind"] {
		case "command":
			Require(validValue(Str(item, "label"), req.Reading), "目标返回值无效")
			output = strconv.FormatInt(req.Reading.Value, 10) + " " + req.Reading.Unit
		case "download", "upload":
			if work.Mode == "ssh" {
				Require(req.Bytes >= 0 && req.Bytes <= MaxSSHFileBytes && Sum.MatchString(req.Digest), "文件校验回执缺失")
			} else {
				Require(req.Bytes > 0 && req.Bytes <= 256 && Sum.MatchString(req.Digest), "文件校验回执缺失")
			}
			output = strconv.Itoa(req.Bytes) + " B"
		case "list":
			output = "listed"
		}
	}
	r.Exec("UPDATE operations SET status=$1,ended_at=clock_timestamp(),output=$2,bytes=$3,sha256=$4 WHERE id=$5",
		status, output, req.Bytes, req.Digest, req.ID)
	return M{"allow": true, "status": status, "output": output}
}
func activeRows(r *Request, row M, op string) bool {
	return allowed(r, Str(row, "group_id"), r.Item("server", op, Str(row, "server_id")))
}
func historyAllowed(r *Request, m M) bool {
	return activeRows(r, m, "history") || m["ended_at"] == nil && (activeRows(r, m, "terminate") || r.Subject == m["actor"] && activeRows(r, m, "connect"))
}
func public(r *Request, row M) M {
	for _, k := range []string{"target", "authority", "receipt", "lease_hash", "gateway_fp", "ticket_hash", "next_check", "reported", "sealed"} {
		delete(row, k)
	}
	row["recorded"] = row["archive"] != nil && row["purged_at"] == nil && row["retained"] == true
	delete(row, "archive")
	return row
}

const timeline = `SELECT x.*,x.retain_until>now() retained,a.ticket_id,a.incident_id,a.reason justification,a.reviewer,p.name policy
 FROM sessions x JOIN applications a ON a.id=x.application_id JOIN records p ON p.id=x.policy_id `

func sessions(r *Request) any {
	rows := r.Rows(timeline+`
 WHERE (NOT $1::bool OR x.ended_at IS NULL) AND ($2='' OR x.actor=$2) AND ($3='' OR x.server_id=$3)
 AND ($4='' OR x.account_id=$4) AND ($5='' OR x.group_id=$5) AND ($6='' OR a.ticket_id=$6)
 AND ($7='' OR a.incident_id=$7) AND ($8='' OR x.id=$8)
 AND (nullif($9,'')::timestamptz IS NULL OR x.issued_at>=nullif($9,'')::timestamptz)
 AND (nullif($10,'')::timestamptz IS NULL OR x.issued_at<nullif($10,'')::timestamptz)
 ORDER BY x.issued_at DESC`, r.Query("online") == "true", r.Query("actor"), r.Query("server"), r.Query("account"), r.Query("group"), r.Query("ticket"), r.Query("incident"), r.Query("session"), r.Query("from"), r.Query("until"))
	out := []M{}
	for _, row := range rows {
		if !historyAllowed(r, row) {
			continue
		}
		out = append(out, public(r, row))
	}
	return r.List(out)
}
func detail(r *Request) any {
	row := r.One(timeline+"WHERE x.id=$1", r.Resource)
	Visible(historyAllowed(r, row))
	row["reviews"] = r.Rows("SELECT actor,remarks,at,state FROM reviews WHERE application_id=$1 ORDER BY at", row["application_id"])
	if activeRows(r, row, "audit") {
		row["views"] = r.Rows("SELECT actor,at,request_id FROM playback_log WHERE session_id=$1 ORDER BY at", r.Resource)
	}
	return public(r, row)
}
func operations(r *Request) any {
	row := sessionRow(r, r.Resource, false)
	id := Str(row, "server_id")
	require(r, Str(row, "group_id"), r.Item("server", "history", id), r.Item("server", "audit", id))
	return r.List(r.Rows(`SELECT * FROM operations WHERE session_id=$1 AND ($2='' OR kind=$2) AND
  ($3='' OR status=$3) AND ($4='' OR risk=$4) ORDER BY seq`, r.Resource, r.Query("kind"), r.Query("result"), r.Query("risk")))
}
