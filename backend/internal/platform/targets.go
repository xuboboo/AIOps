package platform

import (
	"crypto/x509"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// A profile is the complete operation list of one kind of external service.
// An administrator supplies coordinates, a public CA bundle and a managed
// credential. Verbs, paths and authentication schemes are fixed here, so no
// browser or calling module can introduce an arbitrary URL, header or scheme.
type targetOp struct {
	Module      string `json:"module"`
	Name        string `json:"operation"`
	Verb        string `json:"verb"`
	Path        string `json:"path"`
	ContentType string `json:"content_type"`
	Auth        string `json:"auth"`
	Token       string `json:"required_token"`
}

type targetProfile struct {
	Label, Category string
	Port            int
	Health          string // fixed probed path
	Default         string // probed path unless the administrator names another
	Needs           string // "login" or "database"; empty accepts neither
	Ops             []targetOp
}

var targetProfiles = map[string]targetProfile{
	"prometheus": {Label: "Prometheus", Category: "observability", Port: 443, Health: "/-/ready", Needs: "login", Ops: []targetOp{
		{"observability", "identity", "GET", "/api/v1/status/buildinfo", "application/json", "basic", ""},
		{"observability", "query", "POST", "/api/v1/query", "application/x-www-form-urlencoded", "basic", ""},
		{"observability", "write", "POST", "/api/v1/write", "application/x-protobuf", "basic", "observability.monitor.write"},
	}},
	"signoz": {Label: "SigNoz", Category: "observability", Port: 443, Health: "/api/v1/health", Ops: []targetOp{
		{"observability", "identity", "GET", "/api/v1/health", "application/json", "signoz", ""},
		{"observability", "range", "POST", "/api/v5/query_range", "application/json", "signoz", ""},
	}},
	"langfuse": {Label: "Langfuse", Category: "observability", Port: 443, Health: "/api/public/health", Needs: "login", Ops: []targetOp{
		{"observability", "identity", "GET", "/api/public/health", "application/json", "basic", ""},
		{"observability", "usage", "GET", "{metrics}", "application/json", "basic", ""},
	}},
	"postgres": {Label: "PostgreSQL", Category: "other", Port: 5432, Needs: "database"},
	"git": {Label: "Git 仓库", Category: "other", Port: 443, Health: "/health", Ops: []targetOp{
		{"delivery", "git_refs", "GET", "/refs", "application/json", "bearer", ""},
		{"delivery", "git_source", "POST", "/source", "application/json", "bearer", ""},
	}},
	"probe":   {Label: "HTTPS 探测", Category: "observability", Port: 443, Ops: []targetOp{{"observability", "check", "GET", "{health}", "application/json", "bearer", ""}}},
	"message": {Label: "消息中继", Category: "message", Port: 443, Default: "/health"},
	"model":   {Label: "模型服务", Category: "model", Port: 443, Default: "/v1/models"},
}

func (p targetProfile) operations(in targetSpec) []targetOp {
	out := make([]targetOp, 0, len(p.Ops))
	for _, op := range p.Ops {
		switch op.Path {
		case "{health}":
			op.Path = in.Health
		case "{metrics}":
			op.Path = "/api/public/v2/metrics"
			if in.MetricsV1 {
				op.Path = "/api/public/metrics"
			}
		}
		out = append(out, op)
	}
	return out
}

type targetSpec struct {
	Name       string `json:"name"`
	Provider   string `json:"provider"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Login      string `json:"login"`
	Database   string `json:"dbname"`
	Health     string `json:"health_path"`
	Credential string `json:"credential_id"`
	CA         string `json:"ca_pem"`
	MetricsV1  bool   `json:"metrics_v1"`
}

var (
	hostRE     = regexp.MustCompile(`^[a-zA-Z0-9.-]{1,253}$`)
	dnsLabelRE = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
	loginRE    = regexp.MustCompile(`^[A-Za-z0-9_.@-]{1,150}$`)
	databaseRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,62}$`)
	probeRE    = regexp.MustCompile(`^/[a-zA-Z0-9._/-]{1,200}$`)
)

// dnsHost accepts names only. An IP literal cannot carry the certificate
// identity every connection to the target is verified against.
func dnsHost(host string) bool {
	if !hostRE.MatchString(host) {
		return false
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !dnsLabelRE.MatchString(label) {
			return false
		}
	}
	return true
}

// publicBundle accepts certificates only. A bundle holding a private key is
// never stored, and the size bound keeps the row small.
func publicBundle(bundle string) bool {
	return len(bundle) <= 131072 && !strings.Contains(bundle, "PRIVATE KEY") && x509.NewCertPool().AppendCertsFromPEM([]byte(bundle))
}

// probePath is the one caller-supplied path. It follows the same rules the
// controlled exchange enforces before every request to a target.
func probePath(path string) bool {
	return probeRE.MatchString(path) && !strings.Contains(path, "..") && !strings.Contains(path, "//")
}

// normalize returns the stored form of a registration, or the reason it cannot
// be stored. The probed path and the Langfuse metrics version are the only
// variations a profile leaves to the administrator.
func (in targetSpec) normalize() (targetSpec, string) {
	p, known := targetProfiles[in.Provider]
	if !known {
		return in, "不支持的目标类型"
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 80 || strings.ContainsAny(in.Name, "\x00\r\n") {
		return in, "请填写 80 字以内的目标名称"
	}
	in.Host = strings.TrimSpace(in.Host)
	if !dnsHost(in.Host) {
		return in, "目标必须是 DNS 名称，不接受 IP 地址"
	}
	if in.Port == 0 {
		in.Port = p.Port
	}
	if in.Port < 1 || in.Port > 65535 {
		return in, "端口须在 1 到 65535 之间"
	}
	in.Login, in.Database = strings.TrimSpace(in.Login), strings.TrimSpace(in.Database)
	if p.Needs == "" && (in.Login != "" || in.Database != "") {
		return in, "该类型不接受登录名或数据库名"
	}
	if p.Needs != "" && (!loginRE.MatchString(in.Login) || in.Login == "postgres") {
		return in, "请填写专用的登录名"
	}
	if p.Needs == "database" && !databaseRE.MatchString(in.Database) {
		return in, "请填写数据库名"
	}
	if p.Needs == "login" && in.Database != "" {
		return in, "该类型不接受数据库名"
	}
	in.Health = strings.TrimSpace(in.Health)
	switch {
	case p.Health != "":
		in.Health = p.Health
	case in.Health != "":
		if !probePath(in.Health) {
			return in, "探测路径须以 / 开头，只能包含字母、数字和 / _ . -"
		}
	case p.Default != "":
		in.Health = p.Default
	case len(p.Ops) > 0:
		return in, "请填写以 / 开头的探测路径"
	default:
		in.Health = "/" // nothing is probed over HTTPS
	}
	in.MetricsV1 = in.MetricsV1 && in.Provider == "langfuse"
	in.CA = strings.TrimSpace(in.CA)
	if !publicBundle(in.CA) {
		return in, "请提供公开的 CA 证书，不要包含私钥"
	}
	return in, ""
}

// targetCredential admits an existing managed credential of a group the caller
// belongs to. An SSH signing key never becomes a connection credential.
func targetCredential(c *C, id string) {
	Require(IsID(id), "请选择已托管的凭据")
	var kind string
	Must(c.Row("SELECT kind FROM credentials WHERE id=$1", id).Scan(&kind))
	Require(kind != "ssh", "SSH 私钥不能用作连接凭据")
	credentialAccess(c, id, "")
}

func (s *Server) targetRoutes() {
	s.api("GET", "target-profiles", loginRequired, "connection.profiles", func(c *C) any {
		ids := slices.Sorted(maps.Keys(targetProfiles))
		out := make([]M, 0, len(ids))
		for _, id := range ids {
			p := targetProfiles[id]
			out = append(out, M{"id": id, "label": p.Label, "category": p.Category, "port": p.Port, "login": p.Needs != "", "database": p.Needs == "database",
				"health": p.Health + p.Default, "health_fixed": p.Health != "", "https": p.Health != "" || p.Default != "" || len(p.Ops) > 0, "operations": p.operations(targetSpec{Health: "<探测路径>"})})
		}
		return out
	})
	s.api("GET", "connection-targets", adminRequired, "connection.targets", func(c *C) any {
		return c.Rows(`SELECT t.id,t.name,t.provider,t.host,t.port,coalesce(t.login,'') login,coalesce(t.dbname,'') dbname,t.health_path,
   t.enabled,t.credential_id,k.name credential_name,k.kind credential_kind,k.expires_at credential_expires_at,k.revoked_at credential_revoked_at,
   (SELECT count(*) FROM connections co WHERE co.target_id=t.id) connections,
   coalesce((SELECT json_agg(json_build_object('module',o.module,'operation',o.operation,'verb',o.verb,'path',o.path) ORDER BY o.module,o.operation)
     FROM connection_operations o WHERE o.target_id=t.id AND o.enabled),'[]') operations
   FROM connection_target t JOIN credentials k ON k.id=t.credential_id JOIN access_member a ON a.group_id=k.group_id
   WHERE a.user_id=$1 ORDER BY t.name`, c.Subject)
	})
	s.api("POST", "connection-targets", adminRequired, "connection_target.create", func(c *C) any {
		var v targetSpec
		c.Bind(&v)
		in, reason := v.normalize()
		Require(reason == "", reason)
		targetCredential(c, in.Credential)
		c.Resource = NewID()
		c.Status = 201
		c.Exec(`INSERT INTO connection_target(id,name,provider,host,port,login,dbname,health_path,credential_id,ca_pem,backend_id)
   VALUES($1,$2,$3,$4,$5,NULLIF($6,''),NULLIF($7,''),$8,$9,$10,$11)`, c.Resource, in.Name, in.Provider, in.Host, in.Port, in.Login, in.Database, in.Health, in.Credential, in.CA, NewID())
		ops := targetProfiles[in.Provider].operations(in)
		for _, op := range ops {
			c.Exec(`INSERT INTO connection_operations(target_id,module,operation,verb,path,content_type,auth,required_token)
     VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, c.Resource, op.Module, op.Name, op.Verb, op.Path, op.ContentType, op.Auth, op.Token)
		}
		return M{"id": c.Resource, "operations": len(ops)}
	})
	// Coordinates identify a target and never change. To repoint a service,
	// register another target; the old one is disabled once nothing uses it.
	s.api("PUT", "connection-targets/{id}", adminRequired, "connection_target.update", func(c *C) any {
		var v struct {
			Name       string
			Enabled    *bool
			Login      *string
			Dbname     *string `json:"dbname"`
			Credential string  `json:"credential_id"`
			CA         *string `json:"ca_pem"`
		}
		c.Bind(&v)
		next := targetSpec{Credential: v.Credential}
		var previous string
		Must(c.Row(`SELECT name,provider,host,port,coalesce(login,''),coalesce(dbname,''),health_path,credential_id,ca_pem
   FROM connection_target WHERE id=$1 FOR UPDATE`, c.Resource).Scan(&next.Name, &next.Provider, &next.Host, &next.Port, &next.Login, &next.Database, &next.Health, &previous, &next.CA))
		if v.Name != "" {
			next.Name = v.Name
		}
		if v.Login != nil {
			next.Login = *v.Login
		}
		if v.Dbname != nil {
			next.Database = *v.Dbname
		}
		if v.CA != nil {
			next.CA = *v.CA
		}
		if next.Credential == "" {
			next.Credential = previous
		}
		next, reason := next.normalize()
		Require(reason == "", reason)
		if next.Credential != previous {
			targetCredential(c, next.Credential)
		}
		Visible(c.Exec(`UPDATE connection_target SET name=$1,login=NULLIF($2,''),dbname=NULLIF($3,''),credential_id=$4,ca_pem=$5 WHERE id=$6`,
			next.Name, next.Login, next.Database, next.Credential, next.CA, c.Resource) > 0)
		if next.Credential != previous {
			// The recorded probe result belongs to the previous credential version.
			c.Exec("UPDATE connections SET healthy=NULL,tested_version=NULL WHERE target_id=$1", c.Resource)
		}
		if v.Enabled != nil {
			c.Exec("UPDATE connection_target SET enabled=$1 WHERE id=$2", *v.Enabled, c.Resource)
			if !*v.Enabled {
				c.Exec("UPDATE leases SET revoked_at=now() WHERE connection_id IN (SELECT id FROM connections WHERE target_id=$1)", c.Resource)
			}
		}
		return nil
	})
}
