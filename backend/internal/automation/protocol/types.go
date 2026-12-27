// Package protocol is the entire vocabulary exchanged with the ops worker.
package protocol

import (
	"github.com/xuboboo/AIOps/backend/pkg/controlledssh"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
)

type Program struct {
	Engine  string                 `json:"engine"`
	Checks  []string               `json:"checks"`
	Actions []controlledssh.Action `json:"actions,omitempty"`
	Risk    string                 `json:"risk"`
}

func (p Program) Supports() bool {
	if !OneOf(p.Engine, "go-ssh", "ansible-runner-v1") || !OneOf(p.Risk, "L1", "L2") || len(p.Checks) == 0 || len(p.Checks) > 3 {
		return false
	}
	if len(p.Actions) > 1 {
		return false
	}
	for _, a := range p.Actions {
		if !a.Valid() {
			return false
		}
	}
	// A mutating action is only valid as the first step of an L2 remediation
	// template over the direct SSH helper; Ansible/check templates stay
	// read-only. Checks after the action are mandatory post-verification.
	if len(p.Actions) > 0 && (p.Engine != "go-ssh" || p.Risk != "L2") {
		return false
	}
	for i, step := range p.Checks {
		if !controlledssh.IsCheck(step) || slices.Contains(p.Checks[:i], step) {
			return false
		}
	}
	return true
}

// Step is one outcome-bearing operation in execution order: whitelisted
// actions first, then the checks that verify the result.
type Step struct {
	Name    string `json:"name"`
	Action  bool   `json:"action"`
	Service string `json:"service,omitempty"`
}

func (p Program) Steps() []Step {
	out := make([]Step, 0, len(p.Actions)+len(p.Checks))
	for _, a := range p.Actions {
		out = append(out, Step{Name: a.Kind, Action: true, Service: a.Service})
	}
	for _, c := range p.Checks {
		out = append(out, Step{Name: c})
	}
	return out
}

type Work struct {
	Program Program         `json:"program"`
	Digest  string          `json:"digest"`
	Targets []p.SSHEndpoint `json:"targets"`
	Batch   int             `json:"batch_size"`
	Timeout int             `json:"timeout_seconds"`
}

func (w Work) Valid() bool {
	if !w.Program.Supports() || w.Digest != Digest(JSON(w.Program)) || w.Timeout < 2 || w.Timeout > 45 || w.Batch < 1 || w.Batch > 5 || len(w.Targets) == 0 || len(w.Targets) > 16 {
		return false
	}
	ids := map[string]bool{}
	for _, t := range w.Targets {
		if !IsID(t.Server) || !IsID(t.Account) || ids[t.Server] || t.Region != w.Targets[0].Region {
			return false
		}
		ids[t.Server] = true
	}
	return true
}

type Report struct {
	Claim    p.Claim                `json:"claim"`
	Server   string                 `json:"server_id"`
	Step     int                    `json:"step"`
	Value    *controlledssh.Reading `json:"reading,omitempty"`
	Error    string                 `json:"error,omitempty"`
	Duration int64                  `json:"duration_ms"`
}
type End struct {
	Claim  p.Claim `json:"claim"`
	Reason string  `json:"reason"`
}

func Known(code string) bool {
	return OneOf(code, "", "authorization", "certificate", "host_identity", "account", "connection", "destination", "policy", "stopped", "check_failed", "unknown", "invalid_result", "timeout", "cancelled", "approval", "changed")
}
