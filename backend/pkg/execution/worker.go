// Package execution is shared by the physically separated runner programs.
// It deliberately contains no shell interface or database client configuration.
package execution

import (
	"context"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/xuboboo/AIOps/backend/pkg/infra"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"
)

type Worker struct {
	Name, Module, Pool string
	Tools              map[string]string
	Run                func(*Task) string
	Available          func() map[string]string
	client             *http.Client
}
type Task struct {
	*C
	Worker     *Worker
	Claim      p.Claim
	Capability string
}

func (t *Task) Client() *http.Client { return t.Worker.client }
func (t *Task) System(path string, body, out any) {
	t.Platform(t.Worker.client, path, body, out, "")
}
func (t *Task) Call(op string, body, out any) {
	Require(OneOf(op, "start", "step", "record", "finish", "input", "artifact", "check"), "操作未登记")
	t.Do(t.Worker.client, "POST", "https://"+t.Worker.Module+":8080/internal/"+t.Worker.Module+"/v1/execution/"+op, body, out, "")
}
func (t *Task) Pulse() string {
	var current p.Placement
	t.System("dispatch/pulse", t.Claim, &current)
	return current.State
}
func (t *Task) Watch(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, stop := context.WithCancel(parent)
	go func() {
		defer func() {
			if recover() != nil {
				stop()
			}
		}()
		poll := *t
		poll.C = t.Fork(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
				if poll.Pulse() != "running" {
					stop()
					return
				}
			}
		}
	}()
	return ctx, stop
}
func (w *Worker) process(ctx context.Context, name string, msg amqp.Delivery) {
	var offer p.Offer
	Decode(msg.Body, &offer)
	Require(offer.Module == w.Module && msg.MessageId == offer.Job && offer.Node == name && IsID(offer.Job) && IsID(offer.Delegation) && msg.Exchange == "platform.v1" && msg.RoutingKey == w.Pool, "任务身份不匹配")
	t := &Task{C: &C{Context: ctx, ID: offer.Request, Module: w.Name}, Worker: w}
	var out struct{ Lease, Pool, Capability string }
	// A redelivery is never a reason to resume an existing execution.
	t.System("dispatch/claim", offer, &out)
	t.Claim = p.Claim{Offer: offer, Lease: out.Lease}
	t.Capability = out.Capability
	status := "unknown"
	func() {
		defer func() {
			if v := recover(); v != nil {
				_ = ProblemFor(v)
				status = "unknown"
			}
		}()
		Permit(out.Pool == w.Pool && out.Lease != "" && w.Tools[out.Capability] != "")
		status = w.Run(t)
	}()
	t.System("dispatch/complete", p.Completion{Claim: t.Claim, State: status}, nil)
}

type node struct {
	ID, Pool string
	Enabled  bool
	Capacity int
}

func (w *Worker) ping(ctx context.Context) (node, infra.Broker) {
	var state node
	var b infra.Broker
	c := &C{Context: ctx, ID: NewID(), Module: w.Name}
	tools := w.Tools
	if w.Available != nil {
		tools = w.Available()
	}
	c.Platform(w.client, "nodes/heartbeat", M{"version": "v1", "os": runtime.GOOS, "arch": runtime.GOARCH, "tools": tools}, &state, "")
	c.Platform(w.client, "workload", M{"purpose": "broker"}, &b, "")
	Permit(b.User == w.Name && (!state.Enabled || state.Pool == w.Pool && IsID(state.ID)))
	return state, b
}

// Serve only establishes outbound mTLS and AMQPS connections. The node has
// neither a listening management socket nor access to a module database.
func (w *Worker) Serve() {
	w.client = Client()
	ctx, cancel := Signal()
	defer cancel()
	if len(os.Args) == 2 && os.Args[1] == "probe" {
		defer func() {
			if recover() != nil {
				os.Exit(1)
			}
		}()
		c := &C{Context: ctx, ID: NewID()}
		var b infra.Broker
		c.Platform(w.client, "workload", M{"purpose": "broker"}, &b, "")
		Permit(b.User == w.Name)
		return
	}
	caps := 0
	var stop context.CancelFunc
	for ctx.Err() == nil {
		var state node
		var b infra.Broker
		Background(func() { state, b = w.ping(ctx) })
		target := 0
		if state.Enabled {
			target = state.Capacity
		}
		if caps != target {
			if stop != nil {
				stop()
			}
			caps = target
			stop = w.slots(ctx, state.ID, b, caps)
		}
		select {
		case <-ctx.Done():
			if stop != nil {
				stop()
			}
			return
		case <-time.After(2 * time.Second):
		}
	}
}
func (w *Worker) slots(ctx context.Context, id string, b infra.Broker, n int) context.CancelFunc {
	scope, stop := context.WithCancel(ctx)
	for range n {
		go w.listen(scope, ctx, id, b)
	}
	return stop
}
func (w *Worker) listen(ctx, life context.Context, id string, b infra.Broker) {
	for ctx.Err() == nil {
		Background(func() {
			b.Consume(ctx, "task."+strings.ToLower(w.Pool), func(msg amqp.Delivery) { w.process(life, id, msg) })
		})
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
