package bastion

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"time"
)

type Policy struct {
	Server     string    `json:"server_id"`
	Account    string    `json:"account_id"`
	Mode       string    `json:"mode"`
	Starts     time.Time `json:"starts_at"`
	Ends       time.Time `json:"ends_at"`
	Duration   int       `json:"max_seconds"`
	Idle       int       `json:"idle_seconds"`
	Operations []string  `json:"operations"`
	Recording  bool      `json:"recording"`
	Days       int       `json:"retention_days"`
	Ticket     bool      `json:"require_ticket"`
	Parallel   bool      `json:"allow_parallel"`
}

func require(r *Request, group string, items ...p.Item) {
	Permit(slices.Contains(r.Identity.Groups, group) && slices.Contains(r.Joint(items...).Groups, group))
}
func allowed(r *Request, group string, items ...p.Item) bool {
	if !slices.Contains(r.Identity.Groups, group) {
		return false
	}
	for _, d := range r.Batch(items) {
		if !d.Allow || !slices.Contains(d.Groups, group) {
			return false
		}
	}
	return true
}
func subset(ops, max []string) bool {
	seen := map[string]bool{}
	for _, op := range ops {
		if !slices.Contains(max, op) || seen[op] {
			return false
		}
		seen[op] = true
	}
	return slices.Contains(ops, "connect")
}
func (v Policy) valid() bool {
	valid := []string{"connect", "command"}
	if v.Mode == "files" {
		valid = []string{"connect", "list", "upload", "download"}
	}
	return OneOf(v.Mode, "readonly", "files") && subset(v.Operations, valid) && v.Duration >= 5 && v.Duration <= 3600 && v.Idle >= 3 && v.Idle <= v.Duration &&
		v.Days >= 1 && v.Days <= 365 && !v.Starts.IsZero() && v.Ends.After(v.Starts) && v.Ends.Sub(v.Starts) <= 365*24*time.Hour
}
func (v Policy) items(r *Request, policy string, ops ...string) []p.Item {
	items := []p.Item{r.Item("policy", "read", policy), r.Item("server", "read", v.Server), r.Item("account", "read", v.Account)}
	for _, op := range ops {
		items = append(items, r.Item("server", op, v.Server))
		switch op {
		case "connect":
			items = append(items, r.Item("account", "use", v.Account))
		case "approve":
			items = append(items, r.Item("account", "approve", v.Account))
		}
	}
	return items
}
func (v Policy) source(r *Request) (Record, Record) {
	Require(IsID(v.Server) && IsID(v.Account), "从资产选择主机及账号")
	var host, account Record
	r.Read("asset", "/servers/"+v.Server, &host)
	r.Read("asset", "/accounts/"+v.Account, &account)
	Permit(host.ID == v.Server && account.ID == v.Account && account.Data["resource_id"] == host.ID && host.Group == account.Group && slices.Contains(Strings(account.Data, "purposes"), "bastion"))
	Check(host.State == "active" && account.State == "active" && host.Data["test"] == true && host.Data["environment"] == "测试", "此入口只允许受控的测试主机")
	Check(v.Mode == "readonly" && account.Name == "viewer" || v.Mode == "files" && account.Name == "exchange", "账号的目标侧限制必须与访问方式匹配")
	return host, account
}
func savePolicy(r *Request) any {
	var in struct {
		Policy
		Name, State string
		Revision    int
	}
	r.Bind(&in)
	v := in.Policy
	Require(v.valid() && OneOf(in.State, "disabled", "active", "unneeded"), "目标、时段、最长时长、空闲时限、留存天数或操作组合不合法")
	if r.Resource == "" {
		host, _ := v.source(r)
		require(r, host.Group, r.Item("server", "configure", host.ID), r.Item("account", "read", v.Account))
		rec := r.Create("policy", in.Name, host.Group, r.Key(v.Server, v.Account), in.State, Map(v))
		return rec
	}
	prior := r.Get("policy", r.Resource, "manage")
	require(r, prior.Group, r.Item("policy", "manage", prior.ID), r.Item("policy", "read", prior.ID))
	Check(prior.Data["server_id"] == v.Server && prior.Data["account_id"] == v.Account && prior.Data["mode"] == v.Mode, "原策略目标和用途不可替换")
	if in.State == "active" {
		host, _ := v.source(r)
		require(r, prior.Group, r.Item("server", "configure", host.ID), r.Item("account", "read", v.Account))
		Permit(host.Group == prior.Group)
	}
	prior.Name = in.Name
	prior.State = in.State
	prior.Data = Map(v)
	saved := r.Save(prior, in.Revision)
	r.Exec(`UPDATE applications SET state='revoked',terminated_by=$2,terminated_at=now() WHERE policy_id=$1 AND state IN ('pending','more','approved')`, prior.ID, r.Subject)
	r.Exec(`UPDATE sessions SET terminated_at=now(),terminated_by=$2,reason='policy' WHERE policy_id=$1 AND ended_at IS NULL`, prior.ID, r.Subject)
	return saved
}
func policyHistory(r *Request) any {
	rec := r.Get("policy", r.Resource, "manage")
	require(r, rec.Group, r.Item("policy", "read", rec.ID), r.Item("policy", "manage", rec.ID))
	versions := r.Rows("SELECT actor,revision,known_at,snapshot FROM record_history WHERE id=$1 ORDER BY revision DESC", rec.ID)
	return r.List(versions)
}
func available(r *Request) any {
	records := r.ListRecords("policy")
	out := []Record{}
	for _, rec := range records {
		v := As[Policy](rec.Data)
		if !allowed(r, rec.Group, v.items(r, rec.ID)...) {
			continue
		}
		rec.Data["availability"] = "unavailable"
		func() {
			defer func() {
				if err := recover(); err != nil {
					_ = ProblemFor(err)
				}
			}()
			host, account := v.source(r)
			if host.Group != rec.Group {
				return
			}
			rec.Data["resource"] = M{"name": host.Name, "environment": host.Data["environment"], "region": host.Data["region"], "username": account.Name}
			rec.Data["availability"] = rec.State
			if rec.State == "active" && (Now().Before(v.Starts) || !Now().Before(v.Ends)) {
				rec.Data["availability"] = "outside"
			}
		}()
		out = append(out, rec)
	}
	return r.Paginate(out)
}
func Configure(s *Server) {
	s.RequireStorage()
	s.Browse("policy", "policies", nil)
	s.API("GET", "policies/{id}/history", "policy.history", policyHistory)
	s.API("POST", "policies", "policy.create", savePolicy)
	s.API("PUT", "policies/{id}", "policy.manage", savePolicy)
	s.API("GET", "access", "access.list", available)
	s.API("GET", "requests", "request.list", applications)
	s.API("POST", "requests", "request.create", apply)
	s.API("POST", "requests/{id}/review", "request.approve", review)
	s.API("POST", "requests/{id}/supplement", "request.supplement", supplement)
	s.API("POST", "requests/{id}/revoke", "request.revoke", revoke)
	s.API("POST", "requests/{id}/start", "session.issue", issue)
	s.API("GET", "sessions", "session.list", sessions)
	s.API("GET", "sessions/{id}", "session.read", detail)
	s.API("GET", "sessions/{id}/operations", "operation.read", operations)
	s.API("POST", "sessions/{id}/playback", "recording.playback", playback)
	s.API("POST", "sessions/{id}/terminate", "session.terminate", terminate)
	s.Service("POST", "session/claim", "session.claim", claim)
	s.Service("POST", "session/begin", "session.begin", begin)
	s.Service("POST", "session/pulse", "session.pulse", pulse)
	s.Service("POST", "session/before", "operation.before", before)
	s.Service("POST", "session/after", "operation.after", after)
	s.Service("POST", "session/end", "session.end", end)
	s.Mux.HandleFunc("GET /api/bastion/v1/terminal", stream(s))
	go monitor(s)
}
