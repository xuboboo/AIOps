package knowledge

import (
	"slices"

	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

// Library references never grant access to a model, a document, or another library.
// Only one authorized group may cover read, configure and connection.use.
type modelLink struct {
	Revision int      `json:"revision"`
	Group    string   `json:"group_id"`
	Model    string   `json:"model_id"`
	Version  int      `json:"model_version"`
	Enabled  bool     `json:"enabled"`
	Features []string `json:"features"`
}

func current(r *Request) modelLink {
	var v modelLink
	rows := r.Rows(`SELECT revision,group_id,model_id,model_version,enabled,features
   FROM library_model_versions WHERE library_id=$1 ORDER BY revision DESC LIMIT 1`, r.Resource)
	if len(rows) > 0 {
		v = As[modelLink](rows[0])
	} else {
		v.Features = []string{}
	}
	return v
}

func modelOptions(r *Request, group string) []M {
	var rows []M
	r.Platform("models/options", M{"group_id": group, "consumer": r.Resource}, &rows)
	out := []M{}
	for _, row := range rows {
		// The current system catalogue supports a chat capability. An embedding or
		// ranking model is never interchangeable with a chat model.
		if row["kind"] == "chat" {
			out = append(out, M{"model_id": row["model_id"], "version": row["version"], "name": row["name"], "healthy": row["healthy"] == true})
		}
	}
	return out
}

func findChoice(options []M, v modelLink) M {
	for _, o := range options {
		if o["model_id"] == v.Model && o["version"] == float64(v.Version) {
			return o
		}
	}
	return nil
}

func modelRoutes(s *Server) {
	s.API("GET", "libraries/{id}/model", "library.model", modelConfig)
	s.API("PUT", "libraries/{id}/model", "library.model", saveModel)
	s.API("GET", "libraries/{id}/model-use", "library.check", checkUse)
}

func modelConfig(r *Request) any {
	sc := access(r, r.Resource, "model")
	v := current(r)
	g := r.Query("group_id")
	if g == "" {
		g = sc.groups[0]
		if slices.Contains(sc.groups, sc.library.Group) {
			g = sc.library.Group
		}
		if slices.Contains(sc.groups, v.Group) {
			g = v.Group
		}
	}
	Permit(slices.Contains(sc.groups, g))
	choices := modelOptions(r, g)
	visible := g == v.Group && findChoice(choices, v) != nil
	if !visible {
		v.Model = ""
		v.Version = 0
		v.Features = []string{}
	}
	bound := v.Group != ""
	v.Group = g
	// No retired model identifiers, connection details, or hidden group metadata
	// are sent to the browser after the corresponding authority disappears.
	history := r.Rows(`SELECT revision,changed_at,enabled,model_id<>'' AS bound FROM library_model_versions
   WHERE library_id=$1 ORDER BY revision DESC LIMIT 20`, r.Resource)
	return M{"config": v, "bound": bound, "visible": visible, "options": choices, "groups": sc.groups,
		"history": history, "external_allowed": false}
}

type change struct {
	modelLink
	Operation string `json:"operation"`
}

func saveModel(r *Request) any {
	var in change
	r.Bind(&in)
	r.Fetch("library", r.Resource, true)
	sc := access(r, r.Resource, "model")
	previous := current(r)
	Check(previous.Revision == in.Revision, "设置已变更，请刷新后重试")
	next := previous
	switch in.Operation {
	case "bind":
		Permit(slices.Contains(sc.groups, in.Group))
		Require(in.Model != "" && in.Version > 0 && len(in.Features) > 0 && len(in.Features) <= 3, "请选择模型版本及适用功能")
		slices.Sort(in.Features)
		for i, f := range in.Features {
			Require(OneOf(f, "deep_search", "qa", "summary") && (i == 0 || in.Features[i-1] != f), "用途无效或重复")
		}
		opt := findChoice(modelOptions(r, in.Group), in.modelLink)
		Permit(opt != nil)
		Check(opt["healthy"] == true, "模型连接未通过检查")
		next = in.modelLink
	case "disable", "detach":
		Check(previous.Model != "", "当前没有模型引用")
		Require(in.Model == "" && in.Version == 0 && !in.Enabled && len(in.Features) == 0 && in.Group == "", "仅需提供版本和操作")
		next.Enabled = false
		if in.Operation == "detach" {
			next = modelLink{Features: []string{}}
		}
	default:
		Fail(400, "model.operation", "不支持的模型操作")
	}
	next.Revision = previous.Revision + 1
	r.Exec(`INSERT INTO library_model_versions(library_id,revision,group_id,model_id,model_version,enabled,features,actor)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, r.Resource, next.Revision, next.Group, next.Model, next.Version, next.Enabled, next.Features, r.Subject)
	r.Action = "library." + in.Operation
	return M{"revision": next.Revision, "external_allowed": false}
}

// This preflight is for explicit requests only. T06-D approval is outstanding.
// A configured reference can be checked but cannot cause a network inference.
func checkUse(r *Request) any {
	sc := access(r, r.Resource, "read")
	v := current(r)
	feature := r.Query("feature")
	Require(OneOf(feature, "deep_search", "qa", "summary"), "未知用途")
	reason := "disabled"
	if v.Enabled && slices.Contains(v.Features, feature) {
		reason = "unavailable"
		if slices.Contains(sc.groups, v.Group) {
			option := findChoice(modelOptions(r, v.Group), v)
			if option != nil && option["healthy"] == true {
				reason = "policy_locked"
			}
		}
	}
	return M{"allowed": false, "reason": reason}
}
