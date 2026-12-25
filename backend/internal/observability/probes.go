package observability

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func probeRoutes(s *Server) {
	s.API("POST", "probes", "probe.create", func(r *Request) any {
		var in struct {
			Name, Environment string
			Group             string `json:"group_id"`
			Connection        string `json:"connection_id"`
			Business          string `json:"business_id"`
		}
		r.Bind(&in)
		r.CanCreate("probe", in.Group)
		if in.Business != "" {
			Require(IsID(in.Business), "业务标识无效")
			var b Record
			r.Read("asset", "/businesses/"+in.Business, &b)
			Permit(b.Group == in.Group && b.Data["environment"] == in.Environment)
		}
		it := r.Item("probe", "create", in.Group)
		it.Type = "group"
		res := exchange(r, p.Exchange{Access: p.Access{Group: in.Group, Items: []p.Item{it}}, Consumer: in.Group, Connection: in.Connection, Operation: "check"})
		Require(res.Provider == "probe" && res.Storage != "", "请选取经过审批的独立探测目标")
		data := M{"fingerprint": res.Fingerprint, "provider": "probe", "mode": "https", "connection_id": in.Connection, "storage_id": res.Storage, "environment": Text(in.Environment, 48), "business_id": in.Business}
		v := r.Create("probe", in.Name, in.Group, r.Key(in.Connection), "active", data)
		lock(r, v, true)
		return v
	})
	s.API("GET", "probes", "probe.list", func(r *Request) any {
		candidates := []Record{}
		for _, v := range r.ListRecords("probe") {
			if r.Query("business_id") == "" || v.Data["business_id"] == r.Query("business_id") {
				candidates = append(candidates, v)
			}
		}
		ok := judged(r, candidates, func(v Record) []p.Item {
			return []p.Item{r.Item("probe", "read", v.ID), connection(r, v)}
		})
		seq := []Record{}
		for i, v := range candidates {
			if ok[i] {
				seq = append(seq, v)
			}
		}
		return r.Paginate(seq)
	})
	s.API("GET", "probes/{id}", "probe.read", func(r *Request) any {
		v := r.Get("probe", r.Resource, "read")
		Visible(allowed(r, v.Group, r.Item("probe", "read", v.ID), connection(r, v)))
		return v
	})
	s.API("POST", "probes/{id}/check", "probe.check", func(r *Request) any {
		v := r.Get("probe", r.Resource, "read")
		a := p.Access{Group: v.Group, Items: []p.Item{r.Item("probe", "read", v.ID)}}
		res := alive(r, v, "check", nil, a)
		return M{"probe_id": v.ID, "status": "reachable", "elapsed_ms": res.Elapsed, "ttfb_ms": res.FirstByte, "certificate_expires_at": res.Expires, "http_status": res.Status, "at": Now()}
	})
	s.API("DELETE", "probes/{id}", "probe.delete", func(r *Request) any {
		v := r.Get("probe", r.Resource, "delete")
		lock(r, v, false)
		r.Retire(v)
		return nil
	})
}
