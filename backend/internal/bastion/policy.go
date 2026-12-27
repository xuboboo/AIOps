package bastion

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Policy struct {
	Server       string    `json:"server_id"`
	Account      string    `json:"account_id"`
	Mode         string    `json:"mode"`
	Starts       time.Time `json:"starts_at"`
	Ends         time.Time `json:"ends_at"`
	Duration     int       `json:"max_seconds"`
	Idle         int       `json:"idle_seconds"`
	Operations   []string  `json:"operations"`
	FileRoot     string    `json:"file_root,omitempty"`
	DenyCommands []string  `json:"deny_commands,omitempty"`
	Recording    bool      `json:"recording"`
	Days         int       `json:"retention_days"`
	Ticket       bool      `json:"require_ticket"`
	Parallel     bool      `json:"allow_parallel"`
}

func require(r *Request, group string, items ...p.Item) {
	Permit(slices.Contains(r.Identity.Groups, group) && slices.Contains(r.Joint(items...).Groups, group))
}
func allowed(r *Request, group string, items ...p.Item) bool {
	if !slices.Contains(r.Identity.Groups, group) {
		return false
	}
	return r.Index(items).Held(group, items...)
}

// listing authorizes what every row needs in one request and reports whether
// the group of each row holds all of it. Rows in groups the caller does not
// belong to are never asked for, exactly as allowed would not ask for them.
func listing[T any](r *Request, rows []T, group func(T) string, items func(T) []p.Item) []bool {
	member := func(g string) bool { return slices.Contains(r.Identity.Groups, g) }
	keys := []p.Item{}
	for _, row := range rows {
		if member(group(row)) {
			keys = append(keys, items(row)...)
		}
	}
	x := r.Index(keys)
	out := make([]bool, len(rows))
	for i, row := range rows {
		out[i] = member(group(row)) && x.Held(group(row), items(row)...)
	}
	return out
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
	switch v.Mode {
	case "files":
		valid = []string{"connect", "list", "upload", "download"}
	case "ssh":
		valid = []string{"connect", "command", "list", "upload", "download"}
	}
	if !OneOf(v.Mode, "readonly", "files", "ssh") || !subset(v.Operations, valid) ||
		v.Duration < 5 || v.Duration > 86400 || v.Idle < 3 || v.Idle > v.Duration ||
		v.Days < 1 || v.Days > 365 || v.Starts.IsZero() || !v.Ends.After(v.Starts) || v.Ends.Sub(v.Starts) > 365*24*time.Hour {
		return false
	}
	if len(v.DenyCommands) > 32 {
		return false
	}
	for _, pattern := range v.DenyCommands {
		if len(pattern) == 0 || len(pattern) > 256 {
			return false
		}
		if _, err := regexp.Compile(pattern); err != nil {
			return false
		}
	}
	if v.Mode == "ssh" {
		if !slices.Contains(v.Operations, "command") {
			return false
		}
		root := v.FileRoot
		if root == "" {
			root = "/"
		}
		if len(root) > 1024 || !strings.HasPrefix(root, "/") || path.Clean(root) != root || strings.ContainsAny(root, "\x00\r\n") {
			return false
		}
		// An interactive shell may write anywhere its account can. Its complete
		// terminal stream therefore has to be recoverable from audit storage.
		return v.Recording
	}
	return v.Duration >= 5 && v.Duration <= 3600 && v.Idle >= 3 && v.Idle <= v.Duration
}

func (v Policy) commandAllowed(command string) (bool, string) {
	for i, pattern := range v.DenyCommands {
		re, err := regexp.Compile(pattern)
		if err != nil || re.MatchString(command) {
			return false, "命令命中策略禁止规则 #" + strconv.Itoa(i+1)
		}
	}
	return true, ""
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

// linked is whether the account is the policy's account for that very host,
// in the host's group, and enabled for this module.
func (v Policy) linked(host, account Record) bool {
	return host.ID == v.Server && account.ID == v.Account && account.Data["resource_id"] == host.ID && host.Group == account.Group &&
		slices.Contains(Strings(account.Data, "purposes"), "bastion")
}

// usable reports whether a host/account pair may be used by this access mode.
// The two legacy modes remain restricted to the isolated test fixture.
// Interactive SSH can target any active, attested host once policy and
// approval allow it; targetv1 rechecks the host attestation on every step.
func usable(host, account Record, mode string) bool {
	if host.State != "active" || account.State != "active" {
		return false
	}
	if mode == "ssh" {
		return true
	}
	return host.Data["test"] == true && host.Data["environment"] == "测试"
}

// limited is whether the account's remote restrictions match the access mode.
func (v Policy) limited(account Record) bool {
	return v.Mode == "ssh" || v.Mode == "readonly" && account.Name == "viewer" || v.Mode == "files" && account.Name == "exchange"
}
func (v Policy) source(r *Request) (Record, Record) {
	Require(IsID(v.Server) && IsID(v.Account), "从资产选择主机及账号")
	var host, account Record
	r.Read("asset", "/servers/"+v.Server, &host)
	r.Read("asset", "/accounts/"+v.Account, &account)
	Permit(v.linked(host, account))
	Check(usable(host, account, v.Mode), "此入口只允许启用的可用主机")
	Check(v.limited(account), "账号的目标侧限制必须与访问方式匹配")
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
	if v.Mode == "ssh" && v.FileRoot != "" {
		v.FileRoot = path.Clean(v.FileRoot)
	}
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

// sources reads the host and the account of every policy from the asset module,
// a hundred at a time. Whatever could not be read is absent, which leaves the
// policies naming it unavailable, as a refused read does for a single policy.
func sources(r *Request, seq []Policy) (map[string]Record, map[string]Record) {
	hosts, accounts := map[string]Record{}, map[string]Record{}
	kinds := map[string]*map[string]Record{"server": &hosts, "account": &accounts}
	ids, seen := map[string][]string{}, map[string]bool{}
	for _, v := range seq {
		for _, pair := range [][2]string{{"server", v.Server}, {"account", v.Account}} {
			if IsID(pair[1]) && !seen[pair[0]+pair[1]] {
				seen[pair[0]+pair[1]] = true
				ids[pair[0]] = append(ids[pair[0]], pair[1])
			}
		}
	}
	for kind, list := range ids {
		for part := range slices.Chunk(list, 100) {
			func() {
				defer func() {
					if err := recover(); err != nil {
						_ = ProblemFor(err)
					}
				}()
				var page struct {
					Items []Record `json:"items"`
				}
				r.Read("asset", "/"+kind+"s?ids="+strings.Join(part, ",")+"&page_size=100", &page)
				for _, v := range page.Items {
					(*kinds[kind])[v.ID] = v
				}
			}()
		}
	}
	return hosts, accounts
}
func available(r *Request) any {
	records := r.ListRecords("policy")
	type entry struct {
		record Record
		policy Policy
	}
	entries := make([]entry, len(records))
	for i, rec := range records {
		entries[i] = entry{rec, As[Policy](rec.Data)}
	}
	ok := listing(r, entries, func(e entry) string { return e.record.Group }, func(e entry) []p.Item {
		return e.policy.items(r, e.record.ID)
	})
	shown := []entry{}
	for i, e := range entries {
		if ok[i] {
			e.record.Data["availability"] = "unavailable"
			shown = append(shown, e)
		}
	}
	policies := make([]Policy, len(shown))
	for i, e := range shown {
		policies[i] = e.policy
	}
	hosts, accounts := sources(r, policies)
	out := []Record{}
	for _, e := range shown {
		host, account := hosts[e.policy.Server], accounts[e.policy.Account]
		if e.policy.linked(host, account) && usable(host, account, e.policy.Mode) && e.policy.limited(account) && host.Group == e.record.Group {
			e.record.Data["resource"] = M{"name": host.Name, "environment": host.Data["environment"], "region": host.Data["region"], "username": account.Name}
			e.record.Data["availability"] = e.record.State
			if e.record.State == "active" && (Now().Before(e.policy.Starts) || !Now().Before(e.policy.Ends)) {
				e.record.Data["availability"] = "outside"
			}
		}
		out = append(out, e.record)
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
	s.API("GET", "sessions/{id}/commands", "command.read", sessionCommands)
	s.API("GET", "commands", "command.list", allCommands)
	s.API("POST", "sessions/{id}/playback", "recording.playback", playback)
	s.API("POST", "sessions/{id}/terminate", "session.terminate", terminate)
	s.Service("POST", "session/claim", "session.claim", claim)
	s.Service("POST", "session/begin", "session.begin", begin)
	s.Service("POST", "session/pulse", "session.pulse", pulse)
	s.Service("POST", "session/before", "operation.before", before)
	s.Service("POST", "session/after", "operation.after", after)
	s.Service("POST", "session/command", "command.check", commandCheck)
	s.Service("POST", "session/events", "session.events", recordEvents)
	s.Service("POST", "session/size", "session.size", recordSize)
	s.Service("POST", "session/end", "session.end", end)
	s.Mux.HandleFunc("GET /api/bastion/v1/terminal", stream(s))
	go monitor(s)
}
