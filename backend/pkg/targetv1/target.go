// Package targetv1 is a client for the Asset test endpoint contract.
// It keeps an immutable identity and revision, never a user access token.
package targetv1

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
)

type Target struct {
	Host            p.SSHEndpoint `json:"host"`
	HostRevision    int           `json:"host_revision"`
	AccountRevision int           `json:"account_revision"`
	Group           string        `json:"group_id"`
}
type Verification struct {
	ID       string `json:"delegation_id"`
	Job      string `json:"job_id"`
	Version  string `json:"template_version"`
	Type     string `json:"type"`
	Snapshot Target `json:"snapshot"`
}

func (t Target) Items(peer string) []p.Item {
	action := "execute"
	if peer == "bastion" {
		action = "connect"
	}
	if peer == "delivery" {
		action = "release"
	}
	return []p.Item{
		{Type: "server", Permission: peer + ".server." + action, ID: t.Host.Server},
		{Type: "account", Permission: peer + ".account.use", ID: t.Host.Account},
	}
}
func (t Target) Verify(peer string, srv, account Record) {
	Permit(OneOf(peer, "automation", "bastion", "delivery") && srv.Group == t.Group && account.Group == t.Group)
	Check(srv.Kind == "server" && account.Kind == "account" && srv.ID == t.Host.Server && account.ID == t.Host.Account && srv.Revision == t.HostRevision && account.Revision == t.AccountRevision, "目标版本已变化，请重新确认")
	Check(srv.State == "active" && account.State == "active", "仅允许启用的资产")
	// Automation stays test-only. Delivery now accepts operator-configured
	// production server/account pairs through the release permission and the
	// account's explicit "delivery" purpose; bastion is governed by its own
	// policy, approval and host attestation below.
	if peer == "automation" {
		Check(srv.Data["test"] == true && srv.Data["environment"] == "测试", "仅允许启用的测试资产")
	}
	Check(srv.Data["region"] == t.Host.Region && srv.Data["address"] == t.Host.Address && srv.Data["port"] == float64(t.Host.Port), "目标身份或网络区域不符")
	Permit(account.Data["resource_id"] == srv.ID && account.Name == t.Host.User && slices.Contains(Strings(account.Data, "purposes"), peer))
}
func Resolve(r *Request, server, id, group string) Target {
	Require(IsID(server) && IsID(id) && IsID(group), "目标或账号无效")
	var host, account Record
	r.Read("asset", "/servers/"+server, &host)
	r.Read("asset", "/accounts/"+id, &account)
	Permit(host.Group == group && account.Group == group && account.Data["resource_id"] == server)
	var endpoint p.SSHEndpoint
	r.Platform("ssh/endpoint", p.SSHQuery{Server: server, Account: id, Group: group}, &endpoint)
	t := Target{endpoint, host.Revision, account.Revision, group}
	t.Verify(r.S.Name, host, account)
	return t
}
func (t Target) Recheck(r *Request, a Authority) {
	for _, it := range t.Items(r.S.Name) {
		ticket := r.Ticket(a, "asset", it)
		v := Verification{a.Delegation, a.Manifest.Job, a.Manifest.Version, it.Type, t}
		var result struct{ Valid bool }
		r.Do(r.S.Client, "POST", "https://asset:8080/internal/asset/v1/execution/verify", v, &result, ticket)
		Permit(result.Valid)
	}
}
