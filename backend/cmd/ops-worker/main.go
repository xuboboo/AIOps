package main

import (
	"context"
	"sync"
	"time"

	. "github.com/xuboboo/AIOps/backend/internal/automation/protocol"
	"github.com/xuboboo/AIOps/backend/pkg/controlledssh"
	"github.com/xuboboo/AIOps/backend/pkg/execution"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func main() {
	w := execution.Worker{Name: "ops-worker", Module: "automation", Pool: "ops", Tools: map[string]string{"ssh-inspection": "go-ssh/1"}, Run: run}
	w.Serve()
}
func run(t *execution.Task) string {
	reason := perform(t)
	var result p.Placement
	t.Call("finish", End{Claim: t.Claim, Reason: reason}, &result)
	return result.State
}
func perform(t *execution.Task) (reason string) {
	defer func() {
		if v := recover(); v != nil {
			_ = ProblemFor(v)
			reason = "authorization"
		}
	}()
	if t.Capability != "ssh-inspection" {
		return "policy"
	}
	var work Work
	t.Call("start", t.Claim, &work)
	if !work.Valid() {
		return "policy"
	}
	ctx, stop := t.Watch(t.Context)
	defer stop()
	links := make([]*controlledssh.Link, 0, len(work.Targets))
	defer func() {
		for _, l := range links {
			l.Close()
		}
	}()
	// Authenticate every destination before allowing the first operation.
	for _, endpoint := range work.Targets {
		if ctx.Err() != nil {
			return "stopped"
		}
		link, why := controlledssh.Open(t.Fork(ctx), t.Client(), p.SSHCertRequest{Endpoint: endpoint, Job: t.Claim.Job, Delegation: t.Claim.Delegation, Claim: &t.Claim})
		if link == nil {
			return why
		}
		links = append(links, link)
	}
	for first := 0; first < len(links); first += work.Batch {
		last := min(first+work.Batch, len(links))
		if ctx.Err() != nil || t.Pulse() != "running" {
			return "stopped"
		}
		var wg sync.WaitGroup
		failures := make([]string, last-first)
		for n := first; n < last; n++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				failures[n-first] = inspect(ctx, t, work, n, links[n])
			}()
		}
		wg.Wait()
		for _, code := range failures {
			if code != "" {
				return code
			}
		}
	}
	return ""
}
func inspect(ctx context.Context, t *execution.Task, work Work, i int, link *controlledssh.Link) (code string) {
	defer func() {
		if v := recover(); v != nil {
			_ = ProblemFor(v)
			code = "authorization"
		}
	}()
	for n, step := range work.Program.Steps() {
		if ctx.Err() != nil {
			return "stopped"
		}
		req := Report{Claim: t.Claim, Step: n + 1, Server: work.Targets[i].Server}
		var ok struct{ Allow bool }
		t.Call("step", req, &ok)
		Permit(ok.Allow)
		start := Now()
		limited, stop := context.WithTimeout(ctx, time.Duration(work.Timeout)*time.Second)
		var val controlledssh.Reading
		var why string
		if step.Action {
			val, why = link.Remediate(limited, controlledssh.Action{Kind: step.Name, Service: step.Service})
		} else if work.Program.Engine == "ansible-runner-v1" {
			val, why = play(limited, step.Name, link.Check)
		} else {
			val, why = link.Check(limited, step.Name)
		}
		if limited.Err() == context.DeadlineExceeded && why != "" {
			why = "timeout"
		}
		stop()
		req.Duration = time.Since(start).Milliseconds()
		if why == "" {
			req.Value = &val
		} else {
			req.Error = why
		}
		t.Call("record", req, nil)
		if why != "" {
			return why
		}
	}
	return ""
}
