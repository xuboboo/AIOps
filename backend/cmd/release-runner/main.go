package main

import (
	"context"
	. "github.com/xuboboo/AIOps/backend/internal/delivery/protocol"
	"github.com/xuboboo/AIOps/backend/pkg/controlledssh"
	"github.com/xuboboo/AIOps/backend/pkg/execution"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"time"
)

func main() {
	w := execution.Worker{Name: "release-runner", Module: "delivery", Pool: "release", Tools: map[string]string{"release-package": "sftp/3"}, Run: run}
	w.Serve()
}
func run(t *execution.Task) string {
	out := ReleaseOutput{Claim: t.Claim}
	out.Code = publish(t, &out)
	var result p.Placement
	t.Call("finish", out, &result)
	return result.State
}
func publish(t *execution.Task, out *ReleaseOutput) (reason string) {
	defer func() {
		if v := recover(); v != nil {
			_ = ProblemFor(v)
			reason = "authorization"
		}
	}()
	if t.Capability != "release-package" {
		return "policy"
	}
	var in ReleaseInput
	t.Call("start", t.Claim, &in)
	if in.Endpoint.User != "publisher" || Digest(in.Content) != in.Digest {
		return "policy"
	}
	timed, end := context.WithTimeout(t.Context, 45*time.Second)
	defer end()
	ctx, cancel := t.Watch(timed)
	defer cancel()
	link, err := controlledssh.Open(t.Fork(ctx), t.Client(), p.SSHCertRequest{Endpoint: in.Endpoint, Job: t.Claim.Job, Delegation: t.Claim.Delegation, Claim: &t.Claim})
	if link == nil {
		return err
	}
	defer link.Close()
	reason = link.Publish(ctx, in.Directory, in.Application, in.Environment, in.Previous, in.Digest, in.Content, func() bool {
		var ok struct{ Allow bool }
		t.Call("check", t.Claim, &ok)
		return ok.Allow && ctx.Err() == nil
	})
	if reason == "" {
		out.Digest = in.Digest
	}
	return reason
}
