package module

import (
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
)

type Authority struct {
	Manifest   p.Manifest `json:"manifest"`
	Delegation string     `json:"delegation_id"`
	Subject    string     `json:"subject"`
	Group      string     `json:"group_id"`
	Request    string     `json:"request_id"`
}

func (r *Request) Delegate(manifest p.Manifest, group string) Authority {
	var d p.Delegation
	r.Platform("delegations", manifest, &d)
	Permit(d.Allow && d.Subject == r.Subject && d.Group == group && IsID(d.ID))
	return Authority{manifest, d.ID, d.Subject, group, r.ID}
}
func (r *Request) Derive(parent Authority, id string) Authority {
	m := parent.Manifest
	m.Job = id
	m.Triggers = false
	m.TTL = 3600
	var d p.Delegation
	r.System("delegations/"+parent.Delegation+"/derive", m, &d)
	Permit(d.Allow && d.Subject == parent.Subject && d.Group == parent.Group && d.Receipt != "")
	r.Identity.Receipt = d.Receipt
	r.Subject = d.Subject
	return Authority{m, d.ID, d.Subject, d.Group, r.ID}
}
func (r *Request) Authorize(a Authority) {
	var d p.Delegation
	r.System("delegations/"+a.Delegation+"/authorize", a.Manifest, &d)
	Permit(d.Allow && d.ID == a.Delegation && d.Subject == a.Subject && d.Group == a.Group)
}
func (r *Request) Ticket(a Authority, service string, item p.Item) string {
	Permit(slices.Contains(a.Manifest.Items, item))
	var out struct{ Token string }
	r.System("delegations/"+a.Delegation+"/tokens", p.Grant{Manifest: a.Manifest, Audience: service, Target: item}, &out)
	Permit(out.Token != "")
	return out.Token
}
func (r *Request) CheckTicket(id string, v p.Grant) p.Delegation {
	Require(IsID(id) && r.Bearer() != "", "缺少资源凭证")
	var d p.Delegation
	r.Platform("delegations/"+id+"/tokens/verify", v, &d)
	var peer struct{ ID string }
	r.Do(r.S.Client, "GET", "https://platform:8443/internal/platform/v1/service-identities/"+r.Peer, nil, &peer, "")
	Permit(d.Allow && d.Service == peer.ID && d.ID == id)
	return d
}
func (r *Request) VerifyWorker(cl p.Claim, expectedPool string, report bool) p.Placement {
	Permit(cl.Module == r.S.Name && cl.Request == r.ID && IsID(cl.Job))
	var out p.Placement
	r.System("dispatch/verify", p.LeaseProof{Claim: cl, Worker: r.Peer, Fingerprint: r.FP, Result: report}, &out)
	Permit(out.Node == cl.Node && out.Pool == expectedPool)
	return out
}
func (r *Request) Dispatch(a Authority, targets []string, region, pool, capability, node string) p.Placement {
	var out p.Placement
	r.System("dispatch", p.Assignment{Manifest: a.Manifest, Delegation: a.Delegation, Targets: targets, Region: region, Pool: pool, Capability: capability, Node: node}, &out)
	return out
}
func (r *Request) StatusOf(job string, cancel bool) p.Placement {
	Require(IsID(job), "任务编号无效")
	action := "status"
	if cancel {
		action = "cancel"
	}
	var out p.Placement
	r.System("dispatch/"+job+"/"+action, M{}, &out)
	return out
}
