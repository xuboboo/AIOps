package asset

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"strings"
)

type Filter struct {
	Kind        string `json:"kind"`
	Environment string `json:"environment"`
	Tag         string `json:"tag"`
	Subtype     string `json:"subtype"`
	Region      string `json:"region"`
	State       string `json:"state"`
	Owner       string `json:"owner"`
	Group       string `json:"group_id"`
}

func (f Filter) match(v Record) bool {
	for k, val := range Map(f) {
		if val == "" {
			continue
		}
		switch k {
		case "kind":
			if val != v.Kind {
				return false
			}
		case "group_id":
			if val != v.Group {
				return false
			}
		case "state":
			if val != v.State {
				return false
			}
		case "tag":
			if !slices.Contains(Strings(v.Data, k+"s"), val.(string)) {
				return false
			}
		default:
			if !strings.EqualFold(Str(v.Data, k), val.(string)) {
				return false
			}
		}
	}
	return true
}

type Collection struct {
	Name     string   `json:"name"`
	Group    string   `json:"group_id"`
	Mode     string   `json:"mode"`
	Filter   Filter   `json:"filter"`
	Members  []string `json:"members"`
	State    string   `json:"state"`
	Revision int      `json:"revision"`
}

func renderCollection(r *Request, v Record) Record {
	seq := r.Filter(r.Candidates(baseKinds, "TRUE"), "read")
	f := As[Filter](v.Data["filter"])
	ids := Strings(v.Data, "members")
	allowed := []string{}
	for _, a := range seq {
		if (v.Data["mode"] == "static" && slices.Contains(ids, a.ID)) || (v.Data["mode"] == "dynamic" && f.match(a)) {
			allowed = append(allowed, a.ID)
		}
	}
	v.Data["members"] = allowed
	return v
}
func saveCollection(r *Request) any {
	var v Collection
	r.Bind(&v)
	Require(OneOf(v.Mode, "static", "dynamic") && OneOf(v.State, "active", "disabled"), "集合模式或状态无效")
	v.Members = unique(v.Members, 500)
	if v.Mode == "static" {
		for _, id := range v.Members {
			rsc := r.Get("", id, "read")
			Require(slices.Contains(baseKinds, rsc.Kind), "仅能选择基础资产")
		}
	} else {
		v.Members = []string{}
	}
	data := M{"mode": v.Mode, "filter": v.Filter, "members": v.Members}
	if r.Resource == "" {
		return r.Create("collection", v.Name, v.Group, r.Key(v.Group, v.Name), v.State, data)
	}
	old := r.Get("collection", r.Resource, "update")
	for _, id := range Strings(old.Data, "members") {
		r.Get("", id, "read")
	}
	Check(v.Group == old.Group, "请核对组")
	old.Name = v.Name
	old.Data = data
	old.State = v.State
	r.Exec("UPDATE records SET natural_key=$1 WHERE id=$2", r.Key(v.Group, v.Name), old.ID)
	return r.Save(old, v.Revision)
}
func collectionRoutes(s *Server) {
	s.Browse("collection", "collections", renderCollection)
	s.API("POST", "collections", "collection.create", saveCollection)
	s.API("PUT", "collections/{id}", "collection.update", saveCollection)
	s.API("GET", "collections/system", "collection.system", func(r *Request) any {
		counts := map[string]int{}
		for _, v := range matching(r, baseKinds) {
			counts[Str(v.Data, "environment")+"/"+v.Kind]++
		}
		return counts
	})
	s.API("POST", "collections/preview", "collection.preview", func(r *Request) any {
		var in struct {
			Filter      Filter
			Collections []string
			Members     []string
		}
		r.Bind(&in)
		ids := slices.Clone(in.Members)
		for _, id := range in.Collections {
			col := r.Get("collection", id, "read")
			Check(col.State == "active", "集合已停用")
			ids = append(ids, Strings(renderCollection(r, col).Data, "members")...)
		}
		out := []Record{}
		for _, v := range matching(r, baseKinds) {
			if len(in.Collections)+len(in.Members) > 0 && !slices.Contains(ids, v.ID) {
				continue
			}
			if in.Filter.match(v) {
				out = append(out, v)
			}
		}
		return r.Paginate(out)
	})
}
func accountRoutes(s *Server) {
	s.API("POST", "accounts", "account.create", func(r *Request) any {
		var in struct {
			Resource            string `json:"resource_id"`
			Group               string `json:"group_id"`
			Username, Reference string
			Purposes            []string
		}
		r.Bind(&in)
		resource := r.Get("", in.Resource, "read")
		Permit(resource.Group == in.Group && slices.Contains(baseKinds, resource.Kind))
		r.CanCreate("account", in.Group)
		in.Purposes = unique(in.Purposes, 4)
		Require(len(in.Purposes) > 0, "需指定用途")
		for _, p := range in.Purposes {
			Require(OneOf(p, "observability", "automation", "delivery", "bastion"), "账号用途无效")
		}
		in.Username = Text(in.Username, 72)
		Require(!strings.ContainsAny(in.Username, "@:/\\ \t"), "请仅填写账号标识")
		Require(strings.HasPrefix(in.Reference, "vault:") && IsID(strings.TrimPrefix(in.Reference, "vault:")), "需要有效的凭据引用")
		consumer := NewID()
		r.Platform("credentials/reference", M{"reference": in.Reference, "group_id": in.Group, "consumer": consumer, "attached": true}, nil)
		v := r.Create("account", in.Username, in.Group, r.Key(in.Resource, in.Username), "active", M{"resource_id": in.Resource, "purposes": in.Purposes, "reference": in.Reference, "consumer": consumer})
		delete(v.Data, "reference")
		delete(v.Data, "consumer")
		return v
	})
	s.API("GET", "accounts", "account.list", func(r *Request) any {
		ids, picked := named(r), []Record{}
		for _, v := range r.ListRecords("account") {
			if id := Str(v.Data, "resource_id"); (r.Query("resource_id") == "" || id == r.Query("resource_id")) && (ids == nil || slices.Contains(ids, v.ID)) {
				picked = append(picked, v)
			}
		}
		// The asset of every account is read and authorized together.
		targets := make([]string, len(picked))
		for i, v := range picked {
			targets[i] = Str(v.Data, "resource_id")
		}
		ok := readable(r, baseKinds, targets)
		out := []Record{}
		for _, v := range picked {
			if !ok[Str(v.Data, "resource_id")] {
				continue
			}
			delete(v.Data, "reference")
			delete(v.Data, "consumer")
			out = append(out, v)
		}
		return r.Paginate(out)
	})
	s.API("GET", "accounts/{id}", "account.read", func(r *Request) any {
		v := r.Get("account", r.Resource, "read")
		target := r.Get("", Str(v.Data, "resource_id"), "read")
		Require(target.State == "active" && v.State == "active", "账号或资产不可用")
		if r.Peer == "gateway" {
			delete(v.Data, "reference")
			delete(v.Data, "consumer")
		} else {
			Permit(slices.Contains(Strings(v.Data, "purposes"), r.Peer))
		}
		return v
	})
	s.API("DELETE", "accounts/{id}", "account.delete", func(r *Request) any {
		v := r.Get("account", r.Resource, "delete")
		Check(!affected(r, v.ID), "账号仍被使用")
		r.Platform("credentials/reference", M{"reference": v.Data["reference"], "group_id": v.Group, "consumer": v.Data["consumer"], "attached": false}, nil)
		r.Retire(v)
		return nil
	})
}
