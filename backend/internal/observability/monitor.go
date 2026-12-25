package observability

import (
	"net"
	"slices"
	"strings"

	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

type instanceInput struct {
	Name, Provider string
	Group          string `json:"group_id"`
	Connection     string `json:"connection_id"`
}

func exchange(r *Request, in p.Exchange) p.Response {
	var out p.Response
	r.Platform("connections/exchange", in, &out)
	return out
}
func lock(r *Request, v Record, active bool) {
	r.Platform("connections/lock", M{"id": v.ID, "connection_id": v.Data["connection_id"], "consumer": v.Group, "attached": active}, nil)
}
func register(r *Request) any {
	var in instanceInput
	r.Bind(&in)
	r.CanCreate("instance", in.Group)
	Require(OneOf(in.Provider, "prometheus", "signoz", "langfuse") && IsID(in.Connection), "实例类型或连接无效")
	it := r.Item("instance", "create", in.Group)
	it.Type = "group"
	response := exchange(r, p.Exchange{Access: p.Access{Group: in.Group, Items: []p.Item{it}}, Connection: in.Connection, Consumer: in.Group, Operation: "identity"})
	Require(response.Provider == in.Provider && response.Storage != "" && response.Fingerprint != "", "请先验证目标和独立存储标识")
	r.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", response.Storage)
	Check(!r.Exists("SELECT 1 FROM backend_claims WHERE connection_id=$1 OR storage_id=$2 OR fingerprint=$3", in.Connection, response.Storage, response.Fingerprint), "后端身份、连接或存储已被其他实例占用")
	data := M{"connection_id": in.Connection, "provider": in.Provider, "storage_id": response.Storage, "fingerprint": response.Fingerprint, "verified_at": Now(), "verified": true, "native_ui": false}
	v := r.Create("instance", in.Name, in.Group, r.Key(in.Connection), "active", data)
	r.Exec("INSERT INTO backend_claims(instance_id,connection_id,fingerprint,storage_id) VALUES($1,$2,$3,$4)", v.ID, in.Connection, response.Fingerprint, response.Storage)
	lock(r, v, true)
	return v
}

// granted is the rule for one record in one group: every item is held there,
// and nothing in it belongs to another group.
func granted(g string, ds ...p.Decision) bool {
	for _, d := range ds {
		if !d.Allow || !slices.Contains(d.Groups, g) || d.Owner != "" && d.Owner != g {
			return false
		}
	}
	return true
}
func allowed(r *Request, g string, items ...p.Item) bool {
	return granted(g, r.Batch(items)...)
}

// judged authorizes what every record of a listing needs in one request, then
// applies the rule to each record in its own group.
func judged(r *Request, seq []Record, needs func(Record) []p.Item) []bool {
	keys := []p.Item{}
	own := make([][]p.Item, len(seq))
	for i, v := range seq {
		own[i] = needs(v)
		keys = append(keys, own[i]...)
	}
	x := r.Index(keys)
	out := make([]bool, len(seq))
	for i, v := range seq {
		ds := make([]p.Decision, len(own[i]))
		for j, it := range own[i] {
			ds[j] = x[it]
		}
		out[i] = granted(v.Group, ds...)
	}
	return out
}
func connection(r *Request, v Record) p.Item {
	return r.Item("connection", "use", Str(v.Data, "connection_id"))
}
func alive(r *Request, v Record, op string, data []byte, a p.Access) p.Response {
	Check(v.State == "active", "实例已停用")
	out := exchange(r, p.Exchange{Access: a, Connection: Str(v.Data, "connection_id"), Consumer: v.Group, Operation: op, Payload: data})
	if out.Storage != v.Data["storage_id"] || out.Fingerprint != v.Data["fingerprint"] || out.Provider != v.Data["provider"] {
		Fail(503, "identity", "后端身份已变化，请重新核验")
	}
	return out
}
func instanceView(r *Request, v Record, probe bool) Record {
	Visible(allowed(r, v.Group, r.Item("instance", "read", v.ID), connection(r, v)))
	if probe {
		alive(r, v, "identity", nil, p.Access{Group: v.Group, Items: []p.Item{r.Item("instance", "read", v.ID)}})
	}
	v.Data["monitors"] = monitorCounts(r, []Record{v})[v.ID]
	return v
}

// monitorCounts is how many monitors of each listed instance the caller may
// read. The monitors, their authorization and their targets are each read in
// one go rather than once per monitor.
func monitorCounts(r *Request, seq []Record) map[string]int {
	ids, owners := make([]string, len(seq)), make(map[string]Record, len(seq))
	for i, v := range seq {
		ids[i], owners[v.ID] = v.ID, v
	}
	monitors := r.Candidates([]string{"monitor"}, "data->>'instance_id'=ANY($2::text[])", ids)
	keys := make([]p.Item, 0, 2*len(seq)+2*len(monitors))
	for _, v := range seq {
		keys = append(keys, r.Item("instance", "read", v.ID), connection(r, v))
	}
	for _, m := range monitors {
		keys = append(keys, r.Item("monitor", "read", m.ID), r.Item(Str(m.Data, "target_kind"), "read", Str(m.Data, "target_id")))
	}
	x := r.Index(keys)
	targets := targetsVisible(r, monitors)
	counts := map[string]int{}
	for _, m := range monitors {
		v, listed := owners[Str(m.Data, "instance_id")]
		if !listed {
			continue
		}
		d := x[r.Item("monitor", "read", m.ID)]
		if Owned(d, m.Group) && granted(v.Group, d, x[r.Item("instance", "read", v.ID)], x[r.Item(Str(m.Data, "target_kind"), "read", Str(m.Data, "target_id"))], x[connection(r, v)]) && targets[m.ID] {
			counts[v.ID]++
		}
	}
	return counts
}
func instances(r *Request) any {
	seq := r.ListRecords("instance")
	ok := judged(r, seq, func(v Record) []p.Item {
		return []p.Item{r.Item("instance", "read", v.ID), connection(r, v)}
	})
	shown := []Record{}
	for i, v := range seq {
		if ok[i] {
			shown = append(shown, v)
		}
	}
	counts := monitorCounts(r, shown)
	for i := range shown {
		shown[i].Data["monitors"] = counts[shown[i].ID]
	}
	return r.Paginate(shown)
}
func removeInstance(r *Request) any {
	v := r.Get("instance", r.Resource, "delete")
	Check(!r.Exists("SELECT 1 FROM records WHERE kind='monitor' AND data->>'instance_id'=$1 AND deleted_at IS NULL", v.ID), "请先停用并移除监控对象")
	lock(r, v, false)
	r.Exec("DELETE FROM backend_claims WHERE instance_id=$1", v.ID)
	r.Retire(v)
	return nil
}
func source(r *Request, m Record) Record {
	v := r.Fetch("instance", Str(m.Data, "instance_id"), false)
	Permit(v.Group == m.Group)
	return v
}
func items(r *Request, v, m Record, action string) []p.Item {
	return []p.Item{r.Item("monitor", action, m.ID), r.Item("instance", "read", v.ID), r.Item(Str(m.Data, "target_kind"), "read", Str(m.Data, "target_id")), connection(r, v)}
}

// targetsVisible reads the target of every monitor from the asset module, a
// hundred at a time. A monitor whose target is gone, belongs to another group
// or is hidden from the caller is not visible. A refused read leaves every
// target of that request unknown instead of failing the whole listing.
func targetsVisible(r *Request, seq []Record) map[string]bool {
	wanted, seen := []string{}, map[string]bool{}
	for _, m := range seq {
		if id := Str(m.Data, "target_id"); IsID(id) && !seen[id] {
			seen[id] = true
			wanted = append(wanted, id)
		}
	}
	found := map[string]Record{}
	for part := range slices.Chunk(wanted, 100) {
		var page struct {
			Items []Record `json:"items"`
		}
		read := func() (ok bool) {
			defer func() {
				if err := recover(); err != nil {
					p := ProblemFor(err)
					if p.Status != 403 && p.Status != 404 {
						panic(err)
					}
					ok = false
				}
			}()
			r.Read("asset", "/resources?ids="+strings.Join(part, ",")+"&page_size=100", &page)
			return true
		}()
		if read {
			for _, t := range page.Items {
				found[t.ID] = t
			}
		}
	}
	out := make(map[string]bool, len(seq))
	for _, m := range seq {
		t, ok := found[Str(m.Data, "target_id")]
		out[m.ID] = ok && t.Group == m.Group && t.Kind == m.Data["target_kind"] && t.Data["environment"] == m.Data["environment"] && t.State != "retired"
	}
	return out
}
func visibleTarget(r *Request, m Record) bool { return targetsVisible(r, []Record{m})[m.ID] }
func authorize(r *Request, m Record, action string) Record {
	v := source(r, m)
	Visible(allowed(r, m.Group, items(r, v, m, action)...) && visibleTarget(r, m))
	return v
}
func monitors(r *Request) any {
	seq := []Record{}
	for _, m := range r.ListRecords("monitor") {
		if r.Query("instance_id") != "" && r.Query("instance_id") != m.Data["instance_id"] {
			continue
		}
		if r.Query("target_id") != "" && r.Query("target_id") != m.Data["target_id"] {
			continue
		}
		if r.Query("environment") != "" && r.Query("environment") != m.Data["environment"] {
			continue
		}
		seq = append(seq, m)
	}
	// The instances of all the monitors are read in one query.
	sources := instancesOf(r, seq)
	ok := judged(r, seq, func(m Record) []p.Item {
		return items(r, sources[Str(m.Data, "instance_id")], m, "read")
	})
	targets := targetsVisible(r, seq)
	out := []Record{}
	for i, m := range seq {
		if ok[i] && targets[m.ID] {
			out = append(out, m)
		}
	}
	return r.Paginate(out)
}

// instancesOf is the instance of every listed monitor, keyed by identifier.
// A monitor whose instance is gone cannot be shown, and one that points at the
// instance of another group is refused, exactly as source decides for one.
func instancesOf(r *Request, seq []Record) map[string]Record {
	ids := make([]string, len(seq))
	for i, m := range seq {
		ids[i] = Str(m.Data, "instance_id")
	}
	out := map[string]Record{}
	for _, v := range r.Candidates([]string{"instance"}, "id=ANY($2::text[])", ids) {
		out[v.ID] = v
	}
	for _, m := range seq {
		v, found := out[Str(m.Data, "instance_id")]
		Visible(found)
		Permit(v.Group == m.Group)
	}
	return out
}
func bind(r *Request) any {
	var in struct {
		Instance string `json:"instance_id"`
		Target   string `json:"target_id"`
		Step     int    `json:"interval_seconds"`
	}
	r.Bind(&in)
	Require(IsID(in.Target) && in.Step >= 5 && in.Step <= 3600, "目标或采样间隔无效")
	v := r.Get("instance", in.Instance, "read")
	r.CanCreate("monitor", v.Group)
	var target Record
	r.Read("asset", "/resources/"+in.Target, &target)
	Permit(target.Group == v.Group && target.State == "active")
	Check(v.State == "active", "实例不可用于主机观测")
	Visible(allowed(r, v.Group, r.Item("instance", "read", v.ID), connection(r, v), r.Item(target.Kind, "read", target.ID)))
	data := M{"instance_id": v.ID, "target_id": target.ID, "target_kind": target.Kind, "exporter": net.JoinHostPort(Str(target.Data, "address"), "9100"), "environment": target.Data["environment"], "interval_seconds": in.Step, "provider": v.Data["provider"]}
	return r.Create("monitor", target.Name, v.Group, r.Key(in.Instance, in.Target), "active", data)
}
func toggle(r *Request) any {
	var in struct {
		State    string
		Revision int
	}
	r.Bind(&in)
	Require(OneOf(in.State, "excluded", "disabled", "active"), "监控状态无效")
	m := r.Get("monitor", r.Resource, "manage")
	authorize(r, m, "manage")
	m.State = in.State
	return r.Save(m, in.Revision)
}
func config(r *Request) any {
	m := r.Get("monitor", r.Resource, "manage")
	v := authorize(r, m, "manage")
	Check(m.State == "active" && v.State == "active" && m.Data["provider"] == "prometheus", "采集未启用")
	return M{"version": m.Revision, "target_id": m.Data["target_id"], "monitor_id": m.ID,
		"remote_write": M{"url": "/api/observability/v1/write?monitor=" + m.ID, "authorization": M{"type": "Bearer", "credentials_file": "/run/secrets/write-token"}},
		"discovery":    M{"url": "/api/observability/v1/discovery?monitor=" + m.ID, "authorization": M{"type": "Bearer", "credentials_file": "/run/secrets/discovery-token"}},
		"labels":       M{"aiops_target_id": m.Data["target_id"], "aiops_monitor_id": m.ID}, "interval_seconds": m.Data["interval_seconds"], "metrics": metrics}
}
func collector(r *Request, op string) (Record, Record, p.Access) {
	Permit(r.Peer == "gateway")
	id := r.Query("monitor")
	r.Resource = id
	m := r.Fetch("monitor", id, false)
	v := source(r, m)
	Permit(m.State == "active" && v.State == "active" && v.Data["provider"] == "prometheus")
	token := r.Item("monitor", op, id)
	a := p.Access{Group: m.Group, Token: &token, Items: []p.Item{r.Item("instance", "write", v.ID), r.Item(Str(m.Data, "target_kind"), "collect", Str(m.Data, "target_id")), connection(r, v)}}
	var grant struct{ Subject string }
	r.Platform("access/verify", a, &grant)
	r.Subject = grant.Subject
	return m, v, a
}
func discover(r *Request) any {
	m, _, _ := collector(r, "discover")
	return []M{{"targets": []string{Str(m.Data, "exporter")}, "labels": M{"aiops_target_id": m.Data["target_id"], "aiops_monitor_id": m.ID}}}
}
func Configure(s *Server) {
	s.API("GET", "connections", "connection.options", func(r *Request) any {
		group := r.Query("group")
		var out []M
		r.Platform("connections/options", M{"group_id": group, "category": "observability", "consumer": group}, &out)
		return out
	})
	s.API("GET", "instances", "instance.list", instances)
	s.API("GET", "instances/{id}", "instance.read", func(r *Request) any { return instanceView(r, r.Get("instance", r.Resource, "read"), true) })
	s.API("POST", "instances", "instance.create", register)
	s.API("DELETE", "instances/{id}", "instance.delete", removeInstance)
	s.API("GET", "monitors", "monitor.list", monitors)
	s.API("GET", "monitors/{id}", "monitor.read", func(r *Request) any {
		m := r.Get("monitor", r.Resource, "read")
		authorize(r, m, "read")
		return m
	})
	s.API("POST", "monitors", "monitor.create", bind)
	s.API("PUT", "monitors/{id}", "monitor.update", toggle)
	s.API("DELETE", "monitors/{id}", "monitor.delete", func(r *Request) any {
		m := r.Get("monitor", r.Resource, "delete")
		authorize(r, m, "delete")
		Check(m.State != "active", "请先停用采集")
		r.Retire(m)
		return nil
	})
	s.API("GET", "monitors/{id}/usage", "monitor.read", usage)
	s.API("GET", "monitors/{id}/configuration", "monitor.configure", config)
	s.API("GET", "monitors/{id}/window", "monitor.query", window)
	s.API("GET", "metrics", "monitor.metrics", func(r *Request) any { return metrics })
	s.Callback("POST /api/observability/v1/write", "monitor.write", write)
	s.Callback("GET /api/observability/v1/discovery", "monitor.discover", discover)
	probeRoutes(s)
}
