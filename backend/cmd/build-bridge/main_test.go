package main

import (
	. "github.com/xuboboo/AIOps/backend/internal/delivery/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"os"
	"testing"
)

func TestIsolation(t *testing.T) {
	for _, v := range []string{"unknown", "compile", "image"} {
		x := []byte("inert-marker")
		if handle(EngineRequest{Action: v, Input: x, Digest: Digest(x)}).Code != "policy" {
			t.Fail()
		}
	}
}
func TestRealDocker(t *testing.T) {
	if os.Getenv("AIOPS_DOCKER_TEST") != "yes" {
		t.Skip("explicit local Docker test only")
	}
	source := []byte("package main\n\nfunc main() { println(\"demo-1\") }\n")
	out := handle(EngineRequest{Action: "compile", Input: source, Digest: Digest(source)})
	if out.Code != "" {
		t.Fatal(out.Code)
	}
	artifact := handle(EngineRequest{Action: "image", Input: out.Data, Digest: out.Digest})
	if artifact.Code != "" {
		t.Fatal(artifact.Code)
	}
	t.Log(out.Digest, artifact.Digest, artifact.Manifest)
}
