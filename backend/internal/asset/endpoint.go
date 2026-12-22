package asset

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	"github.com/xuboboo/AIOps/backend/pkg/targetv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func verifyEndpoint(r *Request) any {
	var v targetv1.Verification
	r.Bind(&v)
	Require(OneOf(v.Type, "account", "server"), "授权类型无效")
	t := v.Snapshot
	var item p.Item
	for _, it := range t.Items(r.Peer) {
		if it.Type == v.Type {
			item = it
		}
	}
	r.Resource = item.ID
	d := r.CheckTicket(v.ID, p.Grant{Manifest: p.Manifest{Job: v.Job, Version: v.Version}, Target: item})
	Permit(d.Group == t.Group)
	srv := r.Fetch("server", t.Host.Server, false)
	account := r.Fetch("account", t.Host.Account, false)
	t.Verify(r.Peer, srv, account)
	return M{"valid": true}
}
