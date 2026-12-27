package protocol

import (
	"strings"
	"testing"
)

func TestBuildPreflight(t *testing.T) {
	r := Default()
	if !r.Valid() {
		t.Fatal("approved recipe rejected")
	}
	sample := "package main\n\nfunc main() { println(\"demo-1\") }\n"
	if !SafeSource([]byte(sample)) {
		t.Fatal("safe input rejected")
	}
	for _, v := range []string{"marker", "//go:generate marker", ";", "$PWD", "../dir", "*.txt", "| marker", "\n", "../../", "\u0000"} {
		f := Default()
		f.Steps = append(f.Steps, Step{Kind: v})
		if f.Valid() || SafeSource([]byte(sample+v)) {
			t.Fatal("unknown action accepted")
		}
	}
	r.Mode = "native"
	if r.Valid() {
		t.Fatal("unbound native mode")
	}
}

func TestOptionParameters(t *testing.T) {
	r := Default()
	r.Mode = "native"
	r.Node = "11111111-1111-4111-8111-111111111111"
	r.Target = "cmd/app"
	r.Params = []Parameter{
		{Name: "version", Label: "版本", Type: "string", Default: "v1", Required: true},
		{Name: "channel", Type: "choice", Choices: []string{"stable", "beta"}},
		{Name: "feature", Type: "boolean", Default: "false"},
		{Name: "notes", Type: "text"},
	}
	if !r.Valid() {
		t.Fatal("valid parameter recipe rejected")
	}
	got, ok := r.Resolve(map[string]string{"version": "v2", "channel": "beta", "feature": "true", "notes": "line one\nline two"})
	if !ok || got["version"] != "v2" || got["channel"] != "beta" || got["feature"] != "true" || !strings.Contains(got["notes"], "\n") {
		t.Fatalf("resolved defaults/inputs incorrectly: %v %v", ok, got)
	}
	got, ok = r.Resolve(nil)
	if !ok || got["version"] != "v1" || got["channel"] != "stable" || got["feature"] != "false" {
		t.Fatalf("defaults not applied: %v %v", ok, got)
	}
	for _, bad := range []map[string]string{
		{"unknown": "x"}, {"version": ""}, {"channel": "nightly"}, {"feature": "yes"},
		{"version": "line\nbreak"}, {"version": strings.Repeat("x", 1025)},
	} {
		if _, ok := r.Resolve(bad); ok {
			t.Fatalf("invalid inputs accepted: %v", bad)
		}
	}
	for _, mutate := range []func(*Recipe){
		func(x *Recipe) { x.Params[0].Name = "bad name" },
		func(x *Recipe) { x.Params = append(x.Params, Parameter{Name: "version", Type: "string"}) },
		func(x *Recipe) { x.Params[1].Choices = nil },
		func(x *Recipe) { x.Params[1].Default = "nightly" },
		func(x *Recipe) { x.Params[2].Default = "yes" },
		func(x *Recipe) { x.Target = "../outside" },
		func(x *Recipe) { x.Target = "./cmd" },
	} {
		x := r
		x.Params = append([]Parameter(nil), r.Params...)
		mutate(&x)
		if x.Valid() {
			t.Fatalf("invalid parameter recipe accepted: %+v", x)
		}
	}
}
