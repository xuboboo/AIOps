package main

import (
	"context"
	"github.com/xuboboo/AIOps/backend/pkg/controlledssh"
	"os"
	"testing"
	"time"
)

func TestRunnerFailureAndFreshInvocation(t *testing.T) {
	calls := 0
	cb := func(ctx context.Context, name string) (controlledssh.Reading, string) {
		calls++
		if calls == 1 {
			return controlledssh.Reading{}, "connection"
		}
		return controlledssh.Reading{}, ""
	}
	ctx, stop := context.WithTimeout(context.Background(), 45*time.Second)
	defer stop()
	if _, reason := play(ctx, "unsupported", cb); reason != "policy" || calls != 0 {
		t.Fatal("invalid check entered runner")
	}
	if os.Getenv("AIOPS_RUNNER_TEST") != "1" {
		t.Skip("run inside the ops worker image")
	}
	if _, reason := play(ctx, "health", cb); reason != "connection" || calls != 1 {
		t.Fatal("failure lost or automatically retried", reason, calls)
	}
	if _, reason := play(ctx, "health", cb); reason != "" || calls != 2 {
		t.Fatal("new invocation failed", reason, calls)
	}
	stop()
	if _, reason := play(ctx, "health", cb); reason != "stopped" || calls != 2 {
		t.Fatal("cancelled invocation was executed", reason, calls)
	}
}
