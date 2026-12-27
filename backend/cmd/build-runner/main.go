package main

import (
	"context"
	"os"
	"slices"
	"time"

	. "github.com/xuboboo/AIOps/backend/internal/delivery/protocol"
	"github.com/xuboboo/AIOps/backend/pkg/execution"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "relay" {
		relay()
		return
	}
	if len(os.Args) == 1 {
		listen()
	}
	hasCompiler := toolchain()
	tools := func() map[string]string {
		info := map[string]string{"go": Toolchain}
		if hasCompiler {
			info[Native] = Toolchain
		}
		if engine.active.Load() {
			info[Container] = Image
		}
		return info
	}
	w := execution.Worker{Name: "build-runner", Module: "delivery", Pool: "build", Tools: map[string]string{Native: Toolchain, Container: Image}, Available: tools, Run: run}
	w.Serve()
}
func run(t *execution.Task) string {
	out := Output{Claim: t.Claim}
	out.Code = perform(t, &out)
	out.State = "failed"
	switch out.Code {
	case "":
		out.State = "succeeded"
	case "stopped":
		out.State = "cancelled"
	case "unknown":
		out.State = "unknown"
	case "access", "policy":
		out.State = "denied"
	case "timeout":
		out.State = "timeout"
	}
	if out.State != "succeeded" {
		out.Binary = nil
		out.OCI = nil
		out.Manifest = ""
	}
	var result p.Placement
	t.Call("finish", out, &result)
	return result.State
}
func perform(t *execution.Task, out *Output) (reason string) {
	defer func() {
		if e := recover(); e != nil {
			_ = ProblemFor(e)
			reason = "access"
		}
	}()
	var in BuildInput
	t.Call("start", t.Claim, &in)
	cfg := in.Recipe
	sourceKind := in.SourceKind
	if sourceKind == "" {
		sourceKind = "single"
	}
	if !cfg.Valid() || cfg.Capability() != t.Capability || len(in.Source) == 0 || Digest(in.Source) != in.Digest || !SHA.MatchString(in.Commit) ||
		cfg.Node != "" && cfg.Node != t.Claim.Node || !slices.Contains(cfg.Parameters, in.Parameter) {
		return "policy"
	}
	resolved, validInputs := cfg.Resolve(in.Params)
	if !validInputs || !sameParams(resolved, in.Params) {
		return "policy"
	}
	sourceOK := false
	switch sourceKind {
	case "single":
		sourceOK = SafeSource(in.Source)
	case "archive":
		sourceOK = cfg.Mode == "native"
	}
	if !sourceOK {
		return "policy"
	}
	if cfg.Mode == "native" && !toolchain() {
		return "engine"
	}
	if cfg.Capability() == Container && !engine.active.Load() {
		return "engine"
	}
	watch, stop := t.Watch(t.Context)
	defer stop()
	ctx, end := context.WithTimeout(watch, time.Duration(cfg.Timeout)*time.Second)
	defer end()
	for i, st := range cfg.Steps {
		if ctx.Err() != nil || t.Pulse() != "running" {
			if ctx.Err() == context.DeadlineExceeded {
				return "timeout"
			}
			return "stopped"
		}
		tool := Toolchain
		if cfg.Mode == "container" {
			tool = Image
		}
		if st.Kind == "image" {
			tool = "buildkit"
		}
		pr := Progress{Claim: t.Claim, Step: i + 1, State: "running", Tool: tool}
		var permit struct{ Allow bool }
		t.Call("step", pr, &permit)
		Permit(permit.Allow)
		switch st.Kind {
		case "pull", "validate", "dependencies":
			if !sourceOK {
				pr.Code = "policy"
			} else {
				pr.Digest = in.Digest
			}
		case "compile":
			var result EngineResult
			if cfg.Mode == "native" {
				if sourceKind == "archive" {
					result = nativeTree(in.Source, cfg.Target, resolved)
				} else {
					result = native(in.Source)
				}
			} else {
				result = bridge(ctx, "compile", in.Source)
			}
			if result.Code != "" {
				pr.Code = result.Code
			} else if !ELF(result.Data) {
				pr.Code = "validation"
			} else {
				out.Binary = result.Data
				pr.Digest = result.Digest
			}
		case "test":
			if !evaluate(out.Binary, st.Expected) {
				pr.Code = "test"
			}
		case "archive":
			if !ELF(out.Binary) {
				pr.Code = "archive"
			} else {
				pr.Digest = Digest(out.Binary)
			}
		case "image":
			result := bridge(ctx, "image", out.Binary)
			if result.Code != "" {
				pr.Code = result.Code
			} else if !OCI(result.Data, result.Manifest) {
				pr.Code = "digest"
			} else {
				out.OCI = result.Data
				out.Manifest = result.Manifest
				pr.Digest = result.Manifest
			}
		case "wait":
			select {
			case <-ctx.Done():
			case <-time.After(time.Duration(st.Seconds) * time.Second):
			}
		default:
			return "policy"
		}
		if ctx.Err() != nil && pr.Code != "unknown" {
			if ctx.Err() == context.DeadlineExceeded {
				pr.Code = "timeout"
			} else {
				pr.Code = "stopped"
			}
		}
		pr.State = "succeeded"
		if pr.Code != "" {
			pr.State = "failed"
		}
		t.Call("record", pr, nil)
		if pr.Code != "" {
			return pr.Code
		}
	}
	return ""
}

func sameParams(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}
