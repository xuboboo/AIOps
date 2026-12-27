package bastion

import (
	. "github.com/xuboboo/AIOps/backend/internal/bastion/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	"github.com/xuboboo/AIOps/backend/pkg/targetv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"time"
)

func issue(r *Request) any {
	var input struct{ Revision int }
	r.Bind(&input)
	a := requestRow(r, r.Resource, true)
	Permit(a["actor"] == r.Subject)
	Check(a["revision"] == int32(input.Revision), "审批记录已变化")
	rec, v := verified(r, a, "approved")
	ops := Strings(a, "allowed")
	items := v.items(r, rec.ID, append(slices.Clone(ops), "apply")...)
	require(r, rec.Group, items...)
	linked(r, rec.Group, Str(a, "ticket_id"), Str(a, "incident_id"), v.Ticket)
	target := targetv1.Resolve(r, v.Server, v.Account, rec.Group)
	Check(v.Mode == "ssh" && target.Host.User != "" || v.Mode == "readonly" && target.Host.User == "viewer" || v.Mode == "files" && target.Host.User == "exchange", "账号用途不匹配")
	r.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", v.Server)
	if !v.Parallel {
		Check(!r.Exists("SELECT 1 FROM sessions WHERE server_id=$1 AND account_id=$2 AND ended_at IS NULL", v.Server, v.Account), "该账号已有会话")
	}
	id, tok := NewID(), Secret()
	version := Digest(JSON(M{"approval": a["digest"], "target": target}))
	grant := r.Delegate(p.Manifest{Job: id, Version: version, Items: items, TTL: 3600}, rec.Group)
	expires := Now().Add(time.Duration(v.Duration) * time.Second)
	if max := a["valid_to"].(time.Time); expires.After(max) {
		expires = max
	}
	Check(expires.After(Now().Add(2*time.Second)), "剩余授权时间不足")
	until := Now().Add(20 * time.Second)
	if until.After(expires) {
		until = expires
	}
	r.Exec(`INSERT INTO sessions(id,application_id,actor,group_id,server_id,account_id,policy_id,request_id,receipt,state,operations,mode,target,authority,
  expires_at,idle_seconds,ticket_hash,ticket_expires,recording,retain_until)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'issued',$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
		id, r.Resource, r.Subject, rec.Group, v.Server, v.Account, rec.ID, r.ID, r.Identity.Receipt, ops, v.Mode, target, grant, expires, v.Idle, Hash(tok), until, v.Recording, expires.AddDate(0, 0, v.Days))
	r.Exec("UPDATE applications SET state='consumed',consumed_at=clock_timestamp(),revision=revision+1 WHERE id=$1", r.Resource)
	mode := "read"
	if v.Mode == "files" || v.Mode == "ssh" {
		mode = "write"
	}
	occ := acquireSessionOccupancy(r, v.Server, id, rec.Group, grant.Delegation, mode, int(time.Until(expires).Seconds())+30)
	if occ.ID != "" {
		r.Exec("UPDATE sessions SET occupancy_id=$1 WHERE id=$2", occ.ID, id)
	}
	Check(occ.State != "unknown", "目标存在待核验的资源占用，暂不能建立会话")
	r.Resource = id
	r.Status = 201
	return M{"session_id": id, "ticket": tok, "ticket_expires": until, "expires_at": expires, "mode": v.Mode, "operations": ops, "recording": v.Recording}
}

func clockState(row M) string {
	if row["terminated_at"] != nil {
		return Str(row, "reason")
	}
	if Now().After(row["expires_at"].(time.Time)) {
		return "expired"
	}
	if row["state"] == "issued" && Now().After(row["ticket_expires"].(time.Time)) {
		return "expired"
	}
	if t, ok := row["last_activity"].(time.Time); ok && time.Since(t) >= time.Duration(row["idle_seconds"].(int32))*time.Second {
		return "idle"
	}
	if t, ok := row["last_beat"].(time.Time); ok && time.Since(t) > 9*time.Second {
		return "disconnected"
	}
	return ""
}
func live(r *Request, row M) Work {
	Check(row["ended_at"] == nil && clockState(row) == "", "会话已失效")
	a := requestRow(r, Str(row, "application_id"), false)
	rec, v := verified(r, a, "consumed")
	target := As[targetv1.Target](row["target"])
	authority := As[Authority](row["authority"])
	ops := Strings(a, "allowed")
	Permit(authority.Subject == a["actor"] && authority.Group == rec.Group && authority.Subject == row["actor"] &&
		authority.Request == row["request_id"] && authority.Manifest.Job == row["id"] &&
		authority.Manifest.Version == Digest(JSON(M{"approval": a["digest"], "target": target})) &&
		slices.Equal(authority.Manifest.Items, v.items(r, rec.ID, append(slices.Clone(ops), "apply")...)) && slices.Equal(ops, Strings(row, "operations")) &&
		target.Host.Server == v.Server && target.Host.Account == v.Account && target.Group == rec.Group)
	var result struct{ Valid bool }
	r.System("ssh/revalidate", p.SSHCertRequest{Endpoint: target.Host, Job: authority.Manifest.Job, Delegation: authority.Delegation}, &result)
	Permit(result.Valid)
	target.Recheck(r, authority)
	root := v.FileRoot
	if root == "" {
		root = "/"
	}
	return Work{Lease: Lease{Session: Str(row, "id")}, Delegation: authority.Delegation, Endpoint: target.Host, Mode: v.Mode, Operations: ops, FileRoot: root}
}
func sessionRow(r *Request, id string, lock bool) M {
	q := "SELECT * FROM sessions WHERE id=$1"
	if lock {
		q += " FOR UPDATE"
	}
	return r.One(q, id)
}
func claim(r *Request) any {
	var v Ticket
	r.Bind(&v)
	Permit(r.Peer == "session-gateway" && v.Ticket != "" && IsID(v.Session))
	r.Resource = v.Session
	row := sessionRow(r, v.Session, true)
	Permit(row["ticket_hash"] == Hash(v.Ticket) && row["state"] == "issued")
	work := live(r, row)
	work.Secret = Secret()
	cols, rows := v.Cols, v.Rows
	if cols < 20 || cols > 500 {
		cols = 92
	}
	if rows < 5 || rows > 200 {
		rows = 20
	}
	r.Exec(`UPDATE sessions SET gateway_fp=$1,lease_hash=$2,ticket_hash=NULL,state='opening',last_beat=clock_timestamp(),cols=$4,rows=$5
   WHERE id=$3`, r.FP, Hash(work.Secret), v.Session, cols, rows)
	return work
}
func lease(r *Request, v Lease) M {
	Permit(r.Peer == "session-gateway" && IsID(v.Session) && v.Secret != "")
	r.Resource = v.Session
	row := sessionRow(r, v.Session, true)
	Permit(row["gateway_fp"] == r.FP && row["lease_hash"] == Hash(v.Secret) && row["ended_at"] == nil)
	return row
}
func begin(r *Request) any {
	var v Lease
	r.Bind(&v)
	row := lease(r, v)
	Permit(row["state"] == "opening")
	live(r, row)
	r.Exec(`UPDATE sessions SET state='active',started_at=clock_timestamp(),last_activity=clock_timestamp(),last_beat=clock_timestamp() WHERE id=$1`, v.Session)
	return M{"allow": true}
}
func pulse(r *Request) any {
	var v Lease
	r.Bind(&v)
	row := lease(r, v)
	Permit(row["state"] == "active")
	if code := clockState(row); code != "" {
		return M{"reason": code}
	}
	live(r, row)
	r.Exec("UPDATE sessions SET last_beat=clock_timestamp() WHERE id=$1", v.Session)
	return M{"allow": true}
}
func terminate(r *Request) any {
	var in struct{ Reason string }
	r.Bind(&in)
	row := sessionRow(r, r.Resource, true)
	id := Str(row, "server_id")
	op := "terminate"
	if row["actor"] == r.Subject {
		op = "connect"
	}
	require(r, Str(row, "group_id"), r.Item("server", op, id))
	Check(row["ended_at"] == nil && row["terminated_at"] == nil, "会话已结束")
	r.Exec("UPDATE sessions SET terminated_at=clock_timestamp(),terminated_by=$1,reason='interrupt' WHERE id=$2", r.Subject, r.Resource)
	reviewLog(r, Str(row, "application_id"), 0, "interrupt", Text(in.Reason, 160))
	return M{"accepted": true}
}
func finishSession(r *Request, row M, reason string) {
	state := "closed"
	if row["started_at"] == nil {
		state = "denied"
	}
	if c := clockState(row); c != "" {
		reason = c
	}
	r.Exec("UPDATE operations SET ended_at=clock_timestamp(),status='unknown' WHERE session_id=$1 AND status='pending'", row["id"])
	r.Exec(`UPDATE sessions SET state=$2,ended_at=clock_timestamp(),reason=$3,ticket_hash=NULL,lease_hash=NULL,next_check=now() WHERE id=$1`, row["id"], state, reason)
	settleSessionOccupancy(r, row, state, reason)
}
func end(r *Request) any {
	var v Close
	r.Bind(&v)
	row := lease(r, v.Lease)
	Require(IsReason(v.Reason), "未知会话状态")
	finishSession(r, row, v.Reason)
	return nil
}
