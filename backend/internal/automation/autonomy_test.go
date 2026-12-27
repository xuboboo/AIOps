package automation

import (
	"testing"

	. "github.com/xuboboo/AIOps/backend/internal/automation/protocol"
	"github.com/xuboboo/AIOps/backend/pkg/controlledssh"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	"github.com/xuboboo/AIOps/backend/pkg/targetv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func TestPolicyMatchingAndDefaults(t *testing.T) {
	in := policyInput{Name: "磁盘治理", Group: "11111111-1111-4111-8111-111111111111", Template: "22222222-2222-4222-8222-222222222222", Version: 1,
		Targets: []Selection{{Server: "33333333-3333-4333-8333-333333333333", Account: "44444444-4444-4444-8444-444444444444"}}}
	normalizePolicy(&in)
	if in.ArmSeconds != 3600 || in.MaxPerHour != 1 || in.BatchSize != 1 || in.TimeoutSeconds != 20 || len(in.Channels) != 1 || in.Channels[0] != "inbox" {
		t.Fatalf("unexpected defaults: %#v", in)
	}
	validatePolicyInput(&in)
	plan := Plan{Spec: policySpec(in), Program: Program{Engine: "go-ssh", Risk: "L2", Checks: []string{"health"}, Actions: []controlledssh.Action{{Kind: "restart-service", Service: "nginx"}}},
		Targets: []targetv1.Target{{Host: p.SSHEndpoint{Server: in.Targets[0].Server, Account: in.Targets[0].Account}}}}
	row := M{"match_environment": "测试", "match_rule": "host-load", "match_metric": "system.cpu", "match_severity": "critical"}
	sig := alertSignal{Target: in.Targets[0].Server, Environment: "测试", External: "host-load", Metric: "system.cpu", Severity: "critical"}
	if !matchPolicyConditions(row, sig, plan) {
		t.Fatal("matching policy was rejected")
	}
	for _, mutate := range []func(*alertSignal){
		func(s *alertSignal) { s.Environment = "生产" },
		func(s *alertSignal) { s.External = "other" },
		func(s *alertSignal) { s.Metric = "disk.used" },
		func(s *alertSignal) { s.Severity = "warning" },
		func(s *alertSignal) { s.Target = "55555555-5555-4555-8555-555555555555" },
	} {
		changed := sig
		mutate(&changed)
		if matchPolicyConditions(row, changed, plan) {
			t.Errorf("non-matching signal was accepted: %#v", changed)
		}
	}
	// Empty match fields are wildcards; target membership is always required.
	wild := M{"match_environment": "", "match_rule": "", "match_metric": "", "match_severity": ""}
	if !matchPolicyConditions(wild, sig, plan) {
		t.Fatal("wildcard policy should match")
	}
}

func TestPolicyValidationRejectsUnsafeValues(t *testing.T) {
	base := policyInput{Name: "x", Group: "11111111-1111-4111-8111-111111111111", Template: "22222222-2222-4222-8222-222222222222", Version: 1,
		Targets: []Selection{{Server: "33333333-3333-4333-8333-333333333333", Account: "44444444-4444-4444-8444-444444444444"}}, ArmSeconds: 3600, MaxPerHour: 1, BatchSize: 1, TimeoutSeconds: 20}
	bad := []func(*policyInput){
		func(v *policyInput) { v.ArmSeconds = 299 },
		func(v *policyInput) { v.ArmSeconds = 86401 },
		func(v *policyInput) { v.MaxPerHour = 0 },
		func(v *policyInput) { v.CooldownSeconds = -1 },
		func(v *policyInput) { v.MatchRule = "bad\nrule" },
		func(v *policyInput) { v.MatchMetric = "../cpu" },
		func(v *policyInput) { v.MatchSeverity = "disaster" },
		func(v *policyInput) { v.Targets = nil },
		func(v *policyInput) { v.Targets = make([]Selection, 9) },
	}
	for i, mutate := range bad {
		in := base
		mutate(&in)
		failed := false
		func() {
			defer func() {
				if recover() != nil {
					failed = true
				}
			}()
			validatePolicyInput(&in)
		}()
		if !failed {
			t.Errorf("invalid policy %d accepted", i)
		}
	}
}
