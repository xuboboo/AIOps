// session-gateway accepts mTLS only from the bastion service. It has no database,
// AMQP or long-lived SSH credentials, and cannot be used to resume a session.
package main

import (
	"context"
	"github.com/coder/websocket"
	. "github.com/xuboboo/AIOps/backend/internal/bastion/protocol"
	"github.com/xuboboo/AIOps/backend/pkg/controlledssh"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"net/http"
	"os"
	"sync"
	"time"
)

const control = "https://bastion:8080/internal/bastion/v1/session/"

type server struct {
	client *http.Client
	slots  chan struct{}
}

func main() {
	Probe(os.Args, "session-gateway:8081")
	ctx, stop := Signal()
	defer stop()
	s := server{Client(), make(chan struct{}, 32)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /connect", s.open)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ok := false
		Background(func() {
			res, e := s.client.Get("https://bastion:8080/readyz")
			if e == nil {
				defer res.Body.Close()
				ok = res.StatusCode == 200
			}
		})
		if !ok {
			http.Error(w, "unavailable", 503)
			return
		}
		w.WriteHeader(200)
	})
	Serve(ctx, ":8081", mux, MTLS())
}
func (s *server) open(w http.ResponseWriter, r *http.Request) {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		http.Error(w, "busy", 429)
		return
	}
	name, fp := Peer(r)
	if name != "bastion" || r.URL.RawQuery != "" {
		http.Error(w, "denied", 403)
		return
	}
	valid := false
	Background(func() {
		c := NewRequest(w, r, nil, "session-gateway")
		c.Platform(s.client, "peers/verify", M{"name": name, "fingerprint": fp}, nil, "")
		valid = true
	})
	if !valid {
		http.Error(w, "denied", 403)
		return
	}
	ws, e := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if e != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(1 << 20)
	session := &channel{ws: ws, svc: s, reason: "authorization"}
	defer session.end()
	session.serve(r.Context())
}

type channel struct {
	ws     *websocket.Conn
	svc    *server
	work   Work
	reason string
	sendMu sync.Mutex
}

func (c *channel) call(ctx context.Context, op string, body, out any) {
	client := &C{Context: ctx, ID: NewID(), Module: "session-gateway"}
	client.Do(c.svc.client, "POST", control+op, body, out, "")
}
func (c *channel) send(ctx context.Context, v any) bool {
	limit, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	return c.ws.Write(limit, websocket.MessageText, JSON(v)) == nil
}
func (c *channel) end() {
	if err := recover(); err != nil {
		_ = ProblemFor(err)
	}
	ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	if c.work.Secret != "" {
		Background(func() { c.call(ctx, "end", Close{Lease: c.work.Lease, Reason: c.reason}, nil) })
	}
	c.send(ctx, M{"type": "closed", "reason": c.reason})
}
func (c *channel) heartbeat(ctx context.Context, cancel context.CancelCauseFunc) {
	defer func() {
		if recover() != nil {
			cancel(failure("revoked"))
		}
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			var out struct {
				Allow  bool
				Reason string
			}
			limited, stop := context.WithTimeout(ctx, 3*time.Second)
			c.call(limited, "pulse", c.work.Lease, &out)
			stop()
			if !out.Allow {
				if !IsReason(out.Reason) {
					out.Reason = "revoked"
				}
				cancel(failure(out.Reason))
				return
			}
		}
	}
}

type failure string

func (f failure) Error() string { return string(f) }
func (c *channel) serve(parent context.Context) {
	limited, stop := context.WithTimeout(parent, 5*time.Second)
	kind, data, err := c.ws.Read(limited)
	stop()
	if err != nil || kind != websocket.MessageText || len(data) > 200 {
		return
	}
	var ticket Ticket
	Decode(data, &ticket)
	Permit(IsID(ticket.Session) && len(ticket.Ticket) == 43)
	c.call(parent, "claim", ticket, &c.work)
	work := c.work
	Permit(work.Session == ticket.Session && work.Secret != "" && IsID(work.Delegation) &&
		(work.Mode == "readonly" && work.Endpoint.User == "viewer" || work.Mode == "files" && work.Endpoint.User == "exchange" ||
			work.Mode == "ssh" && work.Endpoint.User != ""))
	link, code := controlledssh.Open(&C{Context: parent, ID: NewID()}, c.svc.client, p.SSHCertRequest{Job: work.Session, Delegation: work.Delegation, Endpoint: work.Endpoint})
	if link == nil {
		c.reason = code
		return
	}
	defer link.Close()
	var open struct{ Allow bool }
	c.call(parent, "begin", work.Lease, &open)
	Permit(open.Allow)
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	go c.heartbeat(ctx, cancel)
	c.reason = "disconnected"
	if work.Mode == "ssh" {
		c.serveInteractive(ctx, cancel, link, ticket)
		if cause, ok := context.Cause(ctx).(failure); ok {
			c.reason = string(cause)
		}
		return
	}
	if !c.send(ctx, M{"type": "ready", "mode": work.Mode, "operations": work.Operations}) {
		return
	}
	for ctx.Err() == nil {
		typ, data, e := c.ws.Read(ctx)
		if e != nil {
			break
		}
		frame := SafeFrame(data)
		if typ != websocket.MessageText {
			frame = Frame{Op: "blocked"}
		}
		if frame.Op == "exit" && frame.Name == "" {
			c.reason = "exit"
			return
		}
		c.reason = "revoked"
		if !c.execute(ctx, link, frame) {
			break
		}
		c.reason = "disconnected"
	}
	if cause, ok := context.Cause(ctx).(failure); ok {
		c.reason = string(cause)
	}
}
func (c *channel) execute(ctx context.Context, link *controlledssh.Link, v Frame) bool {
	accessible := Allowed(c.work.Mode, v.Op, v.Name, c.work.Operations)
	op := Operation{Lease: c.work.Lease, Kind: "blocked"}
	if accessible {
		op.Kind = v.Op
		op.Name = v.Name
	} else if OneOf(v.Op, "command", "list", "upload", "download") {
		op.Kind = v.Op
		op.Name = "blocked"
	}
	var verdict Verdict
	c.call(ctx, "before", op, &verdict)
	if !accessible || !verdict.Allow || !IsID(verdict.ID) {
		return c.send(ctx, M{"type": "result", "status": "denied", "output": "blocked"})
	}
	report := Result{Lease: c.work.Lease, ID: verdict.ID}
	remote, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	if remote.Err() != nil {
		return false
	}
	var names []string
	var data []byte
	if v.Op == "command" {
		value, why := link.Check(remote, v.Name)
		report.Code = why
		if why == "" {
			report.Reading = &value
		}
	} else {
		names, data, report.Code = link.Exchange(remote, v.Op, v.Name, v.Data, ReportBody)
		if len(data) > 0 {
			report.Bytes = len(data)
			report.Digest = Digest(data)
		}
	}
	if remote.Err() == context.DeadlineExceeded {
		report.Code = "timeout"
	}
	stop()
	var out struct {
		Allow          bool
		Status, Output string
	}
	c.call(ctx, "after", report, &out)
	if !out.Allow || ctx.Err() != nil {
		return false
	}
	reply := M{"type": "result", "op": v.Op, "name": v.Name, "status": out.Status, "output": out.Output}
	if out.Status == "succeeded" {
		if v.Op == "list" {
			reply["files"] = names
		}
		if v.Op == "download" {
			reply["data"] = data
		}
		if report.Digest != "" {
			reply["sha256"] = report.Digest
		}
	}
	sent := c.send(ctx, reply)
	if OneOf(report.Code, "unknown", "timeout", "connection", "stopped") {
		c.reason = "unknown"
		return false
	}
	return sent
}
