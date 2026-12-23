package protocol

import "testing"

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
