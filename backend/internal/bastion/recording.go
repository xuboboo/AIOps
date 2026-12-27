package bastion

import (
	"bytes"
	"fmt"
	"github.com/xuboboo/AIOps/backend/pkg/infra"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"strconv"
	"time"
)

// The recording is an asciicast v2 of validated input and typed remote
// responses. Neither keystrokes nor file bytes are recorded.
func cast(r *Request, row M) []byte {
	if Str(row, "mode") == "ssh" {
		return castTerminal(r, row)
	}
	var b bytes.Buffer
	enc := func(v any) { b.Write(JSON(v)); b.WriteByte('\n') }
	start := row["started_at"].(time.Time)
	last := 0.0
	frame := func(at time.Time, msg string) {
		offset := max(last, at.Sub(start).Seconds())
		enc([]any{offset, "o", msg + "\r\n"})
		last = offset
	}
	enc(M{"version": 2, "timestamp": start.Unix(), "width": 92, "height": 20, "title": "Restricted access " + Str(row, "id")})
	frame(start, "AIOps | restricted access")
	for _, op := range r.Rows("SELECT * FROM operations WHERE session_id=$1 ORDER BY seq", row["id"]) {
		frame(op["started_at"].(time.Time), "> "+Str(op, "kind")+" "+Str(op, "label"))
		frame(op["ended_at"].(time.Time), Str(op, "status")+" "+Str(op, "output"))
	}
	frame(row["ended_at"].(time.Time), "closed: "+Str(row, "reason"))
	return b.Bytes()
}

// castTerminal replays the complete interactive byte stream captured for an
// SSH session. Input events are stored separately so the audit trail still
// retains the submitted keyboard input; output events render the screen.
func castTerminal(r *Request, row M) []byte {
	var b bytes.Buffer
	enc := func(v any) { b.Write(JSON(v)); b.WriteByte('\n') }
	cols, rows := intValue(row["cols"], 92), intValue(row["rows"], 20)
	enc(M{"version": 2, "timestamp": row["started_at"].(time.Time).Unix(), "width": cols, "height": rows, "title": "AIOps SSH " + Str(row, "id")})
	for _, e := range r.Rows("SELECT offset_ms,direction,data FROM terminal_events WHERE session_id=$1 ORDER BY seq", row["id"]) {
		data, _ := e["data"].([]byte)
		if len(data) == 0 {
			continue
		}
		offset := float64(e["offset_ms"].(int64)) / 1000
		enc([]any{offset, Str(e, "direction"), string(data)})
	}
	return b.Bytes()
}

func intValue(v any, fallback int) int {
	switch n := v.(type) {
	case int:
		return n
	case int32:
		return int(n)
	case int64:
		return int(n)
	case uint32:
		return int(n)
	}
	if n, err := strconv.Atoi(fmt.Sprint(v)); err == nil {
		return n
	}
	return fallback
}
func playback(r *Request) any {
	row := sessionRow(r, r.Resource, true)
	id := Str(row, "server_id")
	require(r, Str(row, "group_id"), r.Item("server", "history", id), r.Item("server", "playback", id), r.Item("server", "audit", id))
	Check(row["archive"] != nil && row["purged_at"] == nil && row["retain_until"].(time.Time).After(Now()), "未启用、录像未就绪或留存已到期")
	ref := As[infra.Object](row["archive"])
	Check(ref.Key == "casts/"+r.Resource+"/"+ref.Digest && ref.Digest == Digest(cast(r, row)), "录像与审计记录不一致")
	body := r.Storage().Get(r, ref)
	r.Exec("INSERT INTO playback_log(session_id,actor,request_id,digest) VALUES($1,$2,$3,$4)", r.Resource, r.Subject, r.ID, ref.Digest)
	return M{"data": string(body), "digest": ref.Digest, "retain_until": row["retain_until"]}
}
func sweep(r *Request, id string) {
	rows := r.Rows("SELECT * FROM sessions WHERE id=$1 FOR UPDATE SKIP LOCKED", id)
	if len(rows) == 0 {
		return
	}
	row := rows[0]
	r.ID = Str(row, "request_id")
	r.Resource = id
	if row["ended_at"] == nil {
		reason := clockState(row)
		if reason != "" {
			finishSession(r, row, reason)
		}
		return
	}
	expired := !row["retain_until"].(time.Time).After(Now())
	if !row["reported"].(bool) {
		reason := Str(row, "reason")
		result := "allowed"
		if row["started_at"] == nil {
			result = "denied"
		} else if OneOf(reason, "unknown", "connection", "storage") {
			result = "failed"
		}
		r.Emit("audit", "session.closed", id, M{"action": "session.closed", "resource": M{"type": "session", "id": id}, "result": result, "receipt": row["receipt"], "diff": M{}})
		r.Exec("UPDATE sessions SET reported=true WHERE id=$1", id)
	}
	if row["sealed"] == false {
		if !expired && row["recording"] == true && row["started_at"] != nil {
			data := cast(r, row)
			st := r.Storage()
			ref := st.Put(r, "casts", id, data)
			Check(bytes.Equal(data, st.Get(r, ref)), "录像校验失败")
			r.Exec("UPDATE sessions SET archive=$2,archived_at=clock_timestamp() WHERE id=$1", id, ref)
		}
		r.Exec("UPDATE sessions SET sealed=true WHERE id=$1", id)
		grant := As[Authority](row["authority"])
		if Now().Before(row["expires_at"].(time.Time)) {
			r.System("delegations/"+grant.Delegation+"/revoke", M{}, nil)
		}
	}
	if expired && row["archive"] != nil && row["purged_at"] == nil {
		ref := As[infra.Object](row["archive"])
		r.Storage().PurgeRecording(r, id, ref)
		r.Exec("UPDATE sessions SET purged_at=clock_timestamp() WHERE id=$1", id)
	}
}
func monitor(s *Server) {
	for s.Context().Err() == nil {
		select {
		case <-s.Context().Done():
			return
		case <-time.After(time.Second):
		}
		Background(func() {
			r := s.Background()
			if !s.Config.Ready(r) {
				return
			}
			for _, item := range r.Rows(`SELECT id FROM sessions WHERE next_check<now() AND (
     (ended_at IS NULL AND (terminated_at IS NOT NULL OR expires_at<=now() OR
     state='issued' AND ticket_expires<=now() OR last_beat<now()-interval '9 seconds' OR last_activity+make_interval(secs=>idle_seconds)<=now()))
     OR (ended_at IS NOT NULL AND NOT sealed) OR (retain_until<=now() AND archive IS NOT NULL AND purged_at IS NULL))
     ORDER BY next_check LIMIT 12`) {
				Background(func() {
					id := Str(item, "id")
					req := s.Background()
					defer func() {
						if e := recover(); e != nil {
							r.Exec("UPDATE sessions SET next_check=now()+interval '4 seconds' WHERE id=$1", id)
							panic(e)
						}
					}()
					req.TX(func() any { sweep(req, id); return nil })
				})
			}
		})
	}
}
