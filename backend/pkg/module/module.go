// Package module implements common request plumbing. Business decisions, routes,
// schemas, and the interpretation of a record's payload stay in the owning service.
package module

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

type Server struct {
	Name   string
	Pool   *pgxpool.Pool
	Mux    *http.ServeMux
	Config *Config
	Client *http.Client
	ctx    context.Context
	Ready  func(context.Context) bool
}
type Request struct {
	*C
	S        *Server
	Identity platformv1.Identity
	Replay   string
	Diff     M // counts of the fields a successful write changed
}
type Endpoint func(*Request) any

func Run(name string, configure func(*Server)) {
	Probe(os.Args, "localhost:8080")
	ctx, cancel := Signal()
	defer cancel()
	pool := DBPool(ctx)
	defer pool.Close()
	s := &Server{Name: name, Pool: pool, Mux: http.NewServeMux(), Config: Watch(ctx, pool, name), Client: Client(), ctx: ctx}
	configure(s)
	go s.deliveryReports(ctx)
	s.Config.Probes(s.Mux, func(ctx context.Context) bool {
		req, err := http.NewRequestWithContext(ctx, "GET", "https://platform:8443/internal/platform/v1/service-identities/"+name, nil)
		if err != nil {
			return false
		}
		resp, err := s.Client.Do(req)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		return resp.StatusCode == 200 && (s.Ready == nil || s.Ready(ctx))
	})
	go s.relay(ctx)
	Serve(ctx, ":8080", s.Mux, MTLS())
}
func (s *Server) Context() context.Context { return s.ctx }
func (r *Request) Platform(route string, body, out any) int {
	return r.C.Platform(r.S.Client, route, body, out, r.Bearer())
}
func (r *Request) System(route string, body, out any) int {
	return r.C.Platform(r.S.Client, route, body, out, "")
}
func (r *Request) Read(module, path string, out any) { r.C.Remote(r.S.Client, module, path, out) }
func (r *Request) ActionOn(kind, action, id string) {
	r.Kind = kind
	r.Action = kind + "." + action
	r.Resource = id
}
func (s *Server) API(method, path, action string, h Endpoint) {
	s.route(method+" /api/"+s.Name+"/v1/"+path, action, true, h)
}
func (s *Server) Service(method, path, action string, h Endpoint) {
	s.route(method+" /internal/"+s.Name+"/v1/"+path, action, false, h)
}
func (s *Server) Callback(pattern, action string, h Endpoint) { s.route(pattern, action, false, h) }

var keyRE = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

func (s *Server) route(pattern, action string, user bool, h Endpoint) {
	s.Mux.HandleFunc(pattern, func(w http.ResponseWriter, req *http.Request) {
		c := NewRequest(w, req, s.Pool, s.Name)
		r := &Request{C: c, S: s}
		c.Action = action
		c.Kind = strings.Split(action, ".")[0]
		c.Resource = c.Param("id")
		c.Respond(func(c *C) any {
			if !s.Config.Ready(c) {
				Fail(503, "configuration", "配置未同步")
			}
			c.Peer, c.FP = Peer(req)
			Permit(c.Peer != "")
			r.System("peers/verify", M{"name": c.Peer, "fingerprint": c.FP}, nil)
			if user {
				Permit(c.Peer == "gateway" || c.R.Method == "GET")
				r.Platform("subject", M{}, &r.Identity)
				c.Subject = r.Identity.Subject
				Permit(c.Subject != "")
			} else {
				c.Subject = c.Peer
			}
			if c.R.Method == "GET" || c.R.Method == "HEAD" {
				result := h(r)
				r.queueAudit("allowed")
				return result
			}
			return c.TX(func() any {
				var key, op string
				if user {
					key = req.Header.Get("Idempotency-Key")
					Require(keyRE.MatchString(key), "请提供 Idempotency-Key")
					op = req.Method + " " + req.URL.RequestURI()
					digest := Digest(c.Raw())
					if c.Exec(`INSERT INTO idempotency(subject,operation,key,body_hash) VALUES($1,$2,$3,$4)
      ON CONFLICT DO NOTHING`, c.Subject, op, key, digest) == 0 {
						var prev string
						Must(c.Row("SELECT body_hash,resource_id FROM idempotency WHERE subject=$1 AND operation=$2 AND key=$3", c.Subject, op, key).Scan(&prev, &r.Replay))
						Check(digest == prev, "相同幂等键不能修改请求内容")
						// Don't replay a stored body that could contain data the user can no longer see.
						// Return only the identifier after a fresh object read decision.
						if r.Replay != "" && IsID(r.Replay) && c.Exists("SELECT 1 FROM records WHERE id=$1 AND deleted_at IS NULL", r.Replay) {
							rec := r.Fetch("", r.Replay, false)
							r.CheckRecord(rec, "read")
							c.Resource = r.Replay
							return M{"id": r.Replay, "replayed": true}
						}
						c.Status = 204
						return nil
					}
				}
				result := h(r)
				if user {
					c.Exec("UPDATE idempotency SET resource_id=$1 WHERE subject=$2 AND operation=$3 AND key=$4", c.Resource, c.Subject, op, key)
				}
				r.queueAudit("allowed")
				return result
			})
		}, func(c *C, p Problem) {
			result := "denied"
			if p.Status >= 500 {
				result = "failed"
			}
			r.queueAudit(result)
		})
	})
}
func (s *Server) Background() *Request {
	c := &C{Context: s.ctx, DB: s.Pool, Pool: s.Pool, ID: NewID(), Subject: s.Name, Module: s.Name}
	return &Request{C: c, S: s}
}
func (r *Request) queueAudit(result string) {
	id := r.Resource
	if !IsID(id) {
		id = "collection"
	}
	if strings.Contains(r.Action, ".") && r.Kind != "" {
		payload := M{"action": r.Action, "resource": M{"type": r.Kind, "id": id}, "result": result, "receipt": r.Identity.Receipt, "diff": auditDiff(r, result)}
		r.Emit("audit", r.Action, id, payload)
	}
}

// auditDiff reports what a successful write changed. A denied or failed
// request rolled back, so it never claims a change.
func auditDiff(r *Request, result string) M {
	if result == "allowed" && r.Diff != nil {
		return r.Diff
	}
	return M{}
}
func (r *Request) Emit(dest, action, id string, data M) string {
	event := NewID()
	r.Exec(`INSERT INTO outbox(event_id,type,actor,request_id,resource_id,data,destination)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, event, r.S.Name+"."+action+".v1", r.Subject, r.ID, id, data, dest)
	return event
}

func (s *Server) relay(ctx context.Context) {
	for ctx.Err() == nil {
		delay := time.Second
		Background(func() {
			cfg := s.Config.Current()
			delay = time.Duration(cfg.OutboxSeconds) * time.Second
			for i := 0; i < cfg.OutboxLimit; i++ {
				if !s.deliver(cfg) {
					break
				}
			}
		})
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
func (s *Server) deliver(cfg Runtime) bool {
	r := s.Background()
	return r.TX(func() any {
		events := r.Rows(`SELECT event_id,type,actor,request_id,resource_id,data,occurred_at,destination FROM outbox
    WHERE sent_at IS NULL AND dead_at IS NULL AND next_attempt<=now()
    ORDER BY occurred_at LIMIT 1 FOR UPDATE SKIP LOCKED`)
		if len(events) == 0 {
			return false
		}
		ev := events[0]
		id := ev["event_id"].(string)
		r.ID = ev["request_id"].(string)
		sent, failure := false, ""
		func() {
			defer func() {
				if v := recover(); v != nil {
					sent = false
					// Keep a sanitized code only. Event data and remote
					// response bodies are never written to the outbox.
					failure = ProblemFor(v).Code
					if len(failure) > 96 {
						failure = failure[:96]
					}
				}
			}()
			if ev["destination"] == "audit" {
				body := ev["data"].(M)
				body["event_id"] = id
				body["occurred_at"] = ev["occurred_at"].(time.Time).UTC()
				r.System("audit/events", body, nil)
				sent = true
			} else if ev["destination"] == "event" {
				r.publish(ev)
				sent = true
			}
		}()
		if sent {
			r.Exec("UPDATE outbox SET sent_at=now() WHERE event_id=$1", id)
		} else {
			r.Exec(`UPDATE outbox SET attempts=attempts+1,next_attempt=now()+make_interval(secs=>least(power(2,attempts),300)),
    last_error=$3,dead_at=CASE WHEN attempts+1>=$2 THEN now() END WHERE event_id=$1`, id, cfg.Retries, failure)
		}
		return true
	}).(bool)
}
