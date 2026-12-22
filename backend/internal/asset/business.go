package asset

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"net/url"
	"slices"
	"strings"
	"time"
)

type Edge struct {
	ID       string `json:"id"`
	From     string `json:"from"`
	Relation string `json:"relation"`
	Status   string `json:"status"`
}
type Business struct {
	Name         string   `json:"name"`
	Group        string   `json:"group_id"`
	Environment  string   `json:"environment"`
	Aliases      []string `json:"aliases"`
	Entries      []string `json:"entries"`
	Owner        string   `json:"owner"`
	Operator     string   `json:"operator"`
	Importance   string   `json:"importance"`
	Description  string   `json:"description"`
	Dependencies []Edge   `json:"dependencies"`
	State        string   `json:"state"`
	Revision     int      `json:"revision"`
}

func describeBusiness(r *Request, v Record, cutoff time.Time) Record {
	var known bool
	v, known = r.At(v, cutoff)
	Visible(known)
	deps := As[[]Edge](v.Data["dependencies"])
	ids := []string{}
	for _, edge := range deps {
		ids = append(ids, edge.ID)
		if edge.From != "" {
			ids = append(ids, edge.From)
		}
	}
	records := r.Filter(r.Candidates(baseKinds, "id=ANY($2::text[])", ids), "read")
	visible := map[string]Record{}
	for _, node := range records {
		prior, found := r.At(node, cutoff)
		if found && prior.Data["environment"] == v.Data["environment"] {
			visible[prior.ID] = prior
		}
	}
	edges := []M{}
	for _, edge := range deps {
		target, ok := visible[edge.ID]
		if !ok {
			continue
		}
		if _, ok := visible[edge.From]; edge.From != "" && !ok {
			continue
		}
		item := Map(edge)
		item["name"] = target.Name
		item["kind"] = target.Kind
		item["revision"] = target.Revision
		item["state"] = target.State
		edges = append(edges, item)
	}
	v.Data["dependencies"] = edges
	return v
}
func saveBusiness(r *Request) any {
	var b Business
	r.Bind(&b)
	b.Name = Text(b.Name, 100)
	b.Aliases = unique(b.Aliases, 30)
	checkEnvironment(r, b.Environment)
	if b.State == "" {
		b.State = "active"
	}
	Require(OneOf(b.State, "active", "disabled") && len(b.Entries) <= 40 && len(b.Dependencies) <= 150, "业务状态或关系数量错误")
	names := append(slices.Clone(b.Aliases), b.Name)
	for i, v := range b.Entries {
		b.Entries[i] = entry(v)
		names = append(names, b.Entries[i])
	}
	r.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "business/"+b.Environment)
	for _, name := range names {
		Check(!r.Exists(`SELECT 1 FROM records WHERE kind='business' AND deleted_at IS NULL AND data->>'environment'=$1 AND id<>$2 AND
  (lower(name)=lower($3) OR EXISTS(SELECT 1 FROM jsonb_array_elements_text(data->'aliases') v WHERE lower(v)=lower($3))
  OR EXISTS(SELECT 1 FROM jsonb_array_elements_text(data->'entries') v WHERE lower(v)=lower($3)))`, b.Environment, r.Resource, name), "所选环境下名称、别名或入口存在冲突")
	}
	nodes := []string{}
	seen := map[string]bool{}
	for _, d := range b.Dependencies {
		Require(IsID(d.ID) && d.From != d.ID && OneOf(d.Relation, "入口", "部署于", "依赖", "转发至", "运行于", "代理至") && OneOf(d.Status, "confirmed", "pending", "expired"), "请确认资源、关系及状态")
		key := d.From + "|" + d.Relation + "|" + d.ID
		Require(!seen[key], "关系重复")
		seen[key] = true
		nodes = append(nodes, d.ID)
	}
	for _, d := range b.Dependencies {
		Require(d.From == "" || slices.Contains(nodes, d.From), "关系来源未登记")
		t := r.Get("", d.ID, "read")
		Check(slices.Contains(baseKinds, t.Kind) && t.Data["environment"] == b.Environment, "资源需属于当前环境")
	}
	if b.Dependencies == nil {
		b.Dependencies = []Edge{}
	}
	if b.Entries == nil {
		b.Entries = []string{}
	}
	data := Map(b)
	for _, k := range []string{"name", "group_id", "revision", "state"} {
		delete(data, k)
	}
	data["confirmed_by"] = r.Subject
	data["confirmed_at"] = Now()
	if r.Resource == "" {
		return r.Create("business", b.Name, b.Group, r.Key(b.Name, b.Environment), b.State, data)
	}
	old := r.Get("business", r.Resource, "update")
	Check(old.Group == b.Group && old.Data["environment"] == b.Environment, "归属或环境不能直接更改")
	for _, dep := range As[[]Edge](old.Data["dependencies"]) {
		r.Get("", dep.ID, "read")
	}
	if old.State != b.State && b.State == "disabled" {
		Check(!affected(r, old.ID), "业务仍被引用")
	}
	r.Exec("UPDATE records SET natural_key=$1 WHERE id=$2", r.Key(b.Name, b.Environment), old.ID)
	old.Data = data
	old.Name = b.Name
	old.State = b.State
	return r.Save(old, b.Revision)
}
func businessRoutes(s *Server) {
	s.API("POST", "businesses", "business.create", saveBusiness)
	s.API("PUT", "businesses/{id}", "business.update", saveBusiness)
	s.API("GET", "businesses/{id}", "business.read", func(r *Request) any {
		return describeBusiness(r, r.Get("business", r.Resource, "read"), parseCutoff(r))
	})
	s.API("GET", "businesses", "business.list", func(r *Request) any {
		cutoff := parseCutoff(r)
		seq := r.Filter(r.Candidates([]string{"business"}, "TRUE"), "read")
		out := []Record{}
		q := strings.TrimSpace(strings.ToLower(r.Query("q")))
		for _, v := range seq {
			at, found := r.At(v, cutoff)
			if !found {
				continue
			}
			if env := r.Query("environment"); env != "" && env != at.Data["environment"] {
				continue
			}
			if st := r.Query("state"); st != "" && st != at.State {
				continue
			}
			if group := r.Query("group"); group != "" && group != at.Group {
				continue
			}
			terms := append(Strings(at.Data, "aliases"), at.Name, Str(at.Data, "owner"))
			for _, u := range Strings(at.Data, "entries") {
				terms = append(terms, u)
				if parsed, e := url.Parse(u); e == nil {
					terms = append(terms, parsed.Hostname())
				}
			}
			matched := q == ""
			for _, term := range terms {
				text := strings.ToLower(strings.TrimSpace(term))
				if text == "" {
					continue
				}
				if r.Query("resolve") == "1" {
					matched = matched || text == q
				} else {
					matched = matched || strings.Contains(text, q)
				}
			}
			if !matched {
				continue
			}
			record := describeBusiness(r, v, cutoff)
			if target := r.Query("resource_id"); target != "" {
				found := false
				for _, edge := range record.Data["dependencies"].([]M) {
					if edge["id"] == target {
						found = true
					}
				}
				if !found {
					continue
				}
			}
			out = append(out, record)
		}
		return r.Paginate(out)
	})
}
