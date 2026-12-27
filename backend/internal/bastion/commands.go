package bastion

import (
	. "github.com/xuboboo/AIOps/backend/internal/bastion/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"strings"
	"unicode/utf8"
)

const maxCommandBytes = 8192

func commandCheck(r *Request) any {
	var in CommandInput
	r.Bind(&in)
	row := lease(r, in.Lease)
	Permit(row["state"] == "active")
	work := live(r, row)
	Check(work.Mode == "ssh", "当前会话不是交互式 SSH 会话")
	Permit(slices.Contains(work.Operations, "command"))
	Require(len(in.Command) > 0 && len(in.Command) <= maxCommandBytes && utf8.ValidString(in.Command) &&
		!strings.ContainsAny(in.Command, "\x00\r\n"), "命令长度或格式无效")
	rec := r.Fetch("policy", Str(row, "policy_id"), false)
	v := As[Policy](rec.Data)
	allow, reason := v.commandAllowed(in.Command)
	risk := "low"
	decision := "allowed"
	if !allow {
		risk, decision = "high", "blocked"
	}
	id := NewID()
	r.Exec(`INSERT INTO commands(id,session_id,command,risk,decision,reason,request_id) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		id, row["id"], in.Command, risk, decision, reason, r.ID)
	r.Exec("UPDATE sessions SET last_activity=clock_timestamp() WHERE id=$1", row["id"])
	if !allow {
		r.Action = "command.block"
	}
	return CommandVerdict{ID: id, Allow: allow, Reason: reason}
}

func recordEvents(r *Request) any {
	var in EventBatch
	r.Bind(&in)
	row := lease(r, in.Lease)
	Permit(row["state"] == "active" && row["ended_at"] == nil)
	Require(len(in.Events) > 0 && len(in.Events) <= 256, "事件批次无效")
	total, input := 0, false
	for _, e := range in.Events {
		Require(e.Seq > 0 && e.OffsetMS >= 0 && e.OffsetMS <= 86400000 &&
			OneOf(e.Direction, "i", "o") && len(e.Data) > 0 && len(e.Data) <= 256<<10, "终端事件无效")
		total += len(e.Data)
		Require(total <= 1<<20, "事件批次过大")
		if e.Direction == "i" {
			input = true
		}
		r.Exec(`INSERT INTO terminal_events(session_id,seq,offset_ms,direction,data) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(session_id,seq) DO NOTHING`, row["id"], e.Seq, e.OffsetMS, e.Direction, e.Data)
	}
	if input {
		r.Exec("UPDATE sessions SET last_activity=clock_timestamp() WHERE id=$1", row["id"])
	}
	r.Action = "" // every byte stream is audited by terminal_events, not the platform audit relay
	return M{"accepted": len(in.Events)}
}

func recordSize(r *Request) any {
	var in SizeInput
	r.Bind(&in)
	row := lease(r, in.Lease)
	Permit(row["state"] == "active" && row["ended_at"] == nil)
	Require(in.Cols >= 20 && in.Cols <= 500 && in.Rows >= 5 && in.Rows <= 200, "终端尺寸无效")
	r.Exec("UPDATE sessions SET cols=$1,rows=$2 WHERE id=$3", in.Cols, in.Rows, row["id"])
	r.Action = ""
	return nil
}

const commandCols = `id,session_id,seq,command,risk,decision,reason,started_at,request_id`

func sessionCommands(r *Request) any {
	row := sessionRow(r, r.Resource, false)
	id := Str(row, "server_id")
	require(r, Str(row, "group_id"), r.Item("server", "history", id), r.Item("server", "audit", id))
	return r.List(r.Rows(`SELECT `+commandCols+` FROM commands WHERE session_id=$1
 AND ($2='' OR decision=$2) AND ($3='' OR strpos(lower(command),lower($3))>0) ORDER BY seq`,
		r.Resource, r.Query("decision"), r.Query("q")))
}

func allCommands(r *Request) any {
	rows := r.Rows(`SELECT c.`+strings.ReplaceAll(commandCols, ",", ",c.")+`,s.actor,s.server_id,s.account_id,s.group_id,s.policy_id,
 s.started_at AS session_started_at,p.name policy FROM commands c
 JOIN sessions s ON s.id=c.session_id JOIN records p ON p.id=s.policy_id
 WHERE ($1='' OR strpos(lower(c.command),lower($1))>0) AND ($2='' OR c.decision=$2)
 AND ($3='' OR s.actor=$3) AND ($4='' OR s.server_id=$4) AND ($5='' OR c.session_id=$5)
 ORDER BY c.seq DESC`, r.Query("q"), r.Query("decision"), r.Query("actor"), r.Query("server"), r.Query("session"))
	out := []M{}
	for _, row := range rows {
		if activeRows(r, row, "audit") || activeRows(r, row, "history") {
			out = append(out, row)
		}
	}
	return r.List(out)
}
