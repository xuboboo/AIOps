package protocol

import (
	"testing"

	"github.com/xuboboo/AIOps/backend/pkg/controlledssh"
)

func TestRemediationProgramRequiresActionAndPostChecks(t *testing.T) {
	good := Program{Engine: "go-ssh", Risk: "L2", Checks: []string{"health", "space"}, Actions: []controlledssh.Action{{Kind: "restart-service", Service: "nginx"}}}
	if !good.Supports() {
		t.Fatal("valid remediation program rejected")
	}
	steps := good.Steps()
	if len(steps) != 3 || !steps[0].Action || steps[0].Name != "restart-service" || steps[0].Service != "nginx" || steps[1].Action || steps[1].Name != "health" || steps[2].Name != "space" {
		t.Fatalf("unexpected step order: %#v", steps)
	}
	bad := []Program{
		{Engine: "go-ssh", Risk: "L1", Checks: []string{"health"}, Actions: good.Actions},
		{Engine: "ansible-runner-v1", Risk: "L2", Checks: []string{"health"}, Actions: good.Actions},
		{Engine: "go-ssh", Risk: "L2", Checks: nil, Actions: good.Actions},
		{Engine: "go-ssh", Risk: "L2", Checks: []string{"health"}, Actions: []controlledssh.Action{{Kind: "restart-service", Service: "nginx;id"}}},
		{Engine: "go-ssh", Risk: "L2", Checks: []string{"health"}, Actions: []controlledssh.Action{{Kind: "shell", Service: "id"}}},
		{Engine: "go-ssh", Risk: "L2", Checks: []string{"health"}, Actions: []controlledssh.Action{{Kind: "restart-service", Service: "nginx"}, {Kind: "restart-service", Service: "redis"}}},
	}
	for i, p := range bad {
		if p.Supports() {
			t.Errorf("bad remediation program %d accepted: %#v", i, p)
		}
	}
	readOnly := Program{Engine: "go-ssh", Risk: "L1", Checks: []string{"health"}}
	if !readOnly.Supports() || len(readOnly.Steps()) != 1 || readOnly.Steps()[0].Action {
		t.Fatal("read-only program behavior changed")
	}
}
