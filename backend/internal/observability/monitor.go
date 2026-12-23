package observability

import (
	"net"
	"slices"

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
func allowed(r *Request, g string, items ...p.Item) bool {
	ds := r.Batch(items)
	for _, d := range ds {
		if !d.Allow || !slices.Contains(d.Groups, g) || d.Owner != "" && d.Owner != g {
			return false
		}
	}
	return true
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
	count := 0
	for _, m := range r.Filter(r.Candidates([]string{"monitor"}, "data->>'instance_id'=$2", v.ID), "read") {
		if allowed(r, v.Group, items(r, v, m, "read")...) && visibleTarget(r, m) {
			count++
		}
	}
	v.Data["monitors"] = count
	return v
}
func instances(r *Request) any {
	seq := []Record{}
	for _, v := range r.ListRecords("instance") {
		if allowed(r, v.Group, r.Item("instance", "read", v.ID), connection(r, v)) {
			seq = append(seq, instanceView(r, v, false))
		}
	}
	return r.Paginate(seq)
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
func visibleTarget(r *Request, m Record) bool {
	var target Record
	id := Str(m.Data, "target_id")
	ok := func() (valid bool) {
		defer func() {
			if err := recover(); err != nil {
				p := ProblemFor(err)
				if p.Status != 403 && p.Status != 404 {
					panic(err)
				}
				valid = false
			}
		}()
		r.Read("asset", "/resources/"+id, &target)
		return true
	}()
	return ok && target.ID == id && target.Group == m.Group && target.Kind == m.Data["target_kind"] && target.Data["environment"] == m.Data["environment"] && target.State != "retired"
}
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
		v := source(r, m)
		if allowed(r, m.Group, items(r, v, m, "read")...) && visibleTarget(r, m) {
			seq = append(seq, m)
		}
	}
	return r.Paginate(seq)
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
