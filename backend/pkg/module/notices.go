package module

import (
	. "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"time"
)

func (r *Request) Recipients(item Item, group, subject string) []Recipient {
	var out []Recipient
	r.System("audience", Audience{Item: item, Group: group, Subject: subject}, &out)
	return out
}
func (r *Request) Notify(resource, event string, a Audience, channels []string, reference, state, path string) {
	if len(channels) == 0 {
		channels = []string{"inbox"}
	}
	for _, user := range r.Recipients(a.Item, a.Group, a.Subject) {
		target := a
		target.Subject = user.ID
		for _, channel := range channels {
			body := Notice{Audience: target, Event: event, Channel: channel, Reference: reference, State: state, Path: path, Occurred: Now()}
			r.Exec(`INSERT INTO notice_queue(resource_id,event_id,recipient,channel,data)
    VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, resource, event, user.ID, channel, body)
		}
	}
}
func (r *Request) Notices(id string) []M {
	return r.Rows(`SELECT id,event_id,recipient,channel,status,attempts,sent_at,created_at,data->>'state' AS state FROM notice_queue WHERE resource_id=$1 ORDER BY created_at DESC,id`, id)
}
func (r *Request) RetryNotice(id, notice string) {
	Check(r.Exec("UPDATE notice_queue SET status='pending',attempts=0,next_attempt=now() WHERE id=$1 AND resource_id=$2 AND status IN ('failed','pending')", notice, id) > 0, "没有可重试的投递")
}
func (s *Server) EnableNotifications() {
	go func() {
		for s.ctx.Err() == nil {
			Background(func() {
				cfg := s.Config.Current()
				for i := 0; i < cfg.OutboxLimit; i++ {
					if !s.sendOne(cfg) {
						break
					}
				}
			})
			select {
			case <-s.ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}
func (s *Server) sendOne(cfg Runtime) bool {
	r := s.Background()
	return r.TX(func() any {
		rows := r.Rows("SELECT id,data FROM notice_queue WHERE status='pending' AND next_attempt<=now() ORDER BY next_attempt,id LIMIT 1 FOR UPDATE SKIP LOCKED")
		if len(rows) == 0 {
			return false
		}
		row := rows[0]
		status := "pending"
		func() {
			defer func() {
				if p := recover(); p != nil {
					switch ProblemFor(p).Status {
					case 400, 403, 404, 409:
						status = "failed"
					}
				}
			}()
			r.System("notifications/deliver", row["data"], nil)
			status = "sent"
		}()
		r.Exec(`UPDATE notice_queue SET attempts=attempts+1,
  next_attempt=now()+make_interval(secs=>least(power(2,attempts+1),600)),
  status=CASE WHEN $1='pending' AND attempts+1>=$2 THEN 'failed' ELSE $1 END,
  sent_at=CASE WHEN $1='sent' THEN now() ELSE NULL END WHERE id=$3`, status, cfg.Retries, row["id"])
		return true
	}).(bool)
}
