package asset

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
)

// Only validate the frozen subset. Do not return new members or re-expand the
// set when an approved dynamic filter begins matching additional resources.
func verifyMembers(r *Request) any {
	var v struct {
		Delegation string `json:"delegation_id"`
		Job        string `json:"job_id"`
		Version    string `json:"template_version"`
		ID         string
		Revision   int
		Members    []string
	}
	r.Bind(&v)
	Require(IsID(v.ID) && len(v.Members) > 0 && len(v.Members) <= 100, "需要不可变目标清单")
	r.Resource = v.ID
	d := r.CheckTicket(v.Delegation, p.Grant{Manifest: p.Manifest{Job: v.Job, Version: v.Version},
		Target: p.Item{ID: v.ID, Permission: r.Peer + ".collection.use", Type: "collection"}})
	col := r.Fetch("collection", v.ID, false)
	Check(col.Revision == v.Revision && col.Group == d.Group && col.State == "active", "集合已变化")
	filter := As[Filter](col.Data["filter"])
	for _, id := range v.Members {
		member := r.Fetch("server", id, false)
		Check(member.State == "active" && member.Group == d.Group && (col.Data["mode"] == "dynamic" && filter.match(member) || col.Data["mode"] == "static" && slices.Contains(Strings(col.Data, "members"), id)), "目标已不适用")
	}
	return M{"valid": true}
}
