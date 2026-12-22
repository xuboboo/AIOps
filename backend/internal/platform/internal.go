package platform

import (
	"encoding/json"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var fingerprintRE = regexp.MustCompile("^[a-f0-9]{64}$")
var actionRE = regexp.MustCompile(`^[a-z0-9_]+(\.[a-z0-9_]+){1,3}$`)

type auditInput struct {
	Receipt  string `json:"receipt"`
	Event    string `json:"event_id"`
	Action   string `json:"action"`
	Result   string `json:"result"`
	Resource struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	} `json:"resource"`
	Occurred   time.Time       `json:"occurred_at"`
	Diff       json.RawMessage `json:"diff"`
	Delegation string          `json:"delegation_id"`
}

func validDiff(raw json.RawMessage) M {
	if raw == nil {
		return M{}
	}
	Require(len(raw) <= 256, "差异摘要过大")
	var m map[string]*uint32
	Decode(raw, &m)
	out := M{}
	for k, v := range m {
		Require(v != nil && OneOf(k, "added", "removed", "updated"), "仅接受无符号变更计数")
		out[k] = *v
	}
	return out
}
func receiveAudit(c *C) any {
	var v auditInput
	c.Bind(&v)
	Require(IsID(v.Event) && actionRE.MatchString(v.Action) && safeName.MatchString(v.Resource.Type) && safeName.MatchString(v.Resource.ID) && !v.Occurred.IsZero() && OneOf(v.Result, "allowed", "denied", "failed"), "审计事件格式无效")
	diff := validDiff(v.Diff)
	actor := c.Service
	if v.Receipt != "" {
		Must(c.Row("SELECT actor FROM audit_subject WHERE receipt=$1 AND service_id=$2 AND request_id=$3", v.Receipt, c.Service, c.ID).Scan(&actor))
	} else if v.Delegation != "" {
		actor = liveJob(c, v.Delegation, false).Subject
	} else if c.Bearer() != "" {
		userAuth(c)
		actor = c.Subject
	}
	n := c.Exec(`INSERT INTO platform_business_audit AS a(event_id,occurred_at,request_id,module,service_id,actor,action,resource_type,resource_id,result,delegation_id,diff)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
 ON CONFLICT(event_id) DO UPDATE SET event_id=excluded.event_id
 WHERE (a.occurred_at,a.request_id,a.module,a.service_id,a.actor,a.action,a.resource_type,a.resource_id,a.result,a.delegation_id,a.diff)
 IS NOT DISTINCT FROM (excluded.occurred_at,excluded.request_id,excluded.module,excluded.service_id,excluded.actor,excluded.action,excluded.resource_type,excluded.resource_id,excluded.result,excluded.delegation_id,excluded.diff)`,
		v.Event, v.Occurred, c.ID, c.Peer, c.Service, actor, v.Action, v.Resource.Type, v.Resource.ID, v.Result, v.Delegation, diff)
	Check(n == 1, "同一事件 ID 的审计内容不一致")
	return M{"event_id": v.Event, "request_id": c.ID}
}
func (s *Server) internalRoutes() {
	s.delegationRoutes()
	s.internal("audit/events", serviceRequired, "audit.ingest", receiveAudit)
	s.api("GET", "audit", loginRequired, "audit.read", func(c *C) any {
		Permit(c.Admin || c.Exists("SELECT 1 FROM effective_access WHERE user_id=$1 AND permission='platform.audit.read' AND resource_type='group' AND group_id=resource_id", c.Subject))
		p, size := c.Page()
		rows := c.Rows(`SELECT *,count(*) OVER() AS matching FROM platform_business_audit
   WHERE ($1='' OR request_id=$1) AND ($2='' OR module=$2) AND ($3='' OR result=$3)
   AND ($4='' OR actor=$4) AND ($5='' OR resource_id=$5 OR delegation_id=$5)
   AND ($6='' OR action ILIKE '%'||$6||'%')
   ORDER BY occurred_at DESC,event_id LIMIT $7 OFFSET $8`, c.Query("request_id"), c.Query("module"), c.Query("result"), c.Query("actor"), c.Query("resource"), c.Query("q"), size, (p-1)*size)
		var total any = 0
		if len(rows) > 0 {
			total = rows[0]["matching"]
		}
		return M{"items": rows, "total": total, "page": p, "page_size": size}
	})
	s.api("GET", "services", adminRequired, "service.list", func(c *C) any {
		return c.Rows(`SELECT s.*,ARRAY(SELECT group_id FROM service_group_scope WHERE service_id=s.id ORDER BY group_id) extra_groups
   FROM services s ORDER BY s.name`)
	})
	s.api("POST", "services", adminRequired, "service.create", func(c *C) any {
		var v struct{ Name, Group string }
		c.Bind(&v)
		Require(safeName.MatchString(v.Name) && v.Name != "platform" && v.Name != "gateway", "服务名无效")
		c.Resource = NewID()
		c.Exec("INSERT INTO services(id,name,group_id,purpose) VALUES($1,$2,$3,'token')", c.Resource, v.Name, v.Group)
		c.Status = 201
		return M{"id": c.Resource}
	})
	s.api("PUT", "services/{id}", adminRequired, "service.update", func(c *C) any {
		var v struct{ Enabled bool }
		c.Bind(&v)
		Visible(c.Exec("UPDATE services SET enabled=$1 WHERE id=$2 AND purpose<>'gateway'", v.Enabled, c.Resource) > 0)
		if !v.Enabled {
			c.Exec("UPDATE tokens SET revoked_at=now() WHERE service_id=$1 AND revoked_at IS NULL", c.Resource)
			c.Exec("UPDATE delegations SET revoked_at=now() WHERE service_id=$1 AND revoked_at IS NULL", c.Resource)
		}
		return nil
	})
	s.api("PUT", "services/{id}/groups/{group}", adminRequired, "service.scope", func(c *C) any {
		var v struct{ Attached bool }
		c.Bind(&v)
		g := c.Param("group")
		Permit(c.Exists("SELECT 1 FROM services WHERE id=$1 AND group_id<>$2 AND (enabled OR NOT $3) AND purpose<>'gateway'", c.Resource, g, v.Attached))
		if v.Attached {
			c.Exec("INSERT INTO service_group_scope VALUES($1,$2) ON CONFLICT DO NOTHING", c.Resource, g)
		} else {
			c.Exec("DELETE FROM service_group_scope WHERE service_id=$1 AND group_id=$2", c.Resource, g)
		}
		return nil
	})
	s.api("GET", "service-identities", adminRequired, "identity.list", func(c *C) any {
		return c.Rows("SELECT i.*,s.name FROM service_identities i JOIN services s ON s.id=i.service_id ORDER BY s.name,i.not_before DESC")
	})
	s.api("PUT", "service-identities/{id}", adminRequired, "identity.rotate", saveIdentity)
	s.api("DELETE", "service-identities/{id}", adminRequired, "identity.revoke", saveIdentity)
	s.route("GET /internal/platform/v1/service-identities/{id}", serviceRequired, "identity.read", func(c *C) any {
		return c.One(`SELECT s.id,s.name,i.cert_fingerprint,i.expires_at FROM services s JOIN service_identities i ON i.service_id=s.id
   WHERE (s.id=$1 OR s.name=$1) AND s.enabled AND i.revoked_at IS NULL AND now() BETWEEN i.not_before AND i.expires_at
   AND (s.purpose<>'api' OR EXISTS(SELECT 1 FROM available_modules WHERE id=s.name AND enabled))`, c.Resource)
	})
	s.internal("peers/verify", serviceRequired, "identity.verify", func(c *C) any {
		var in struct{ Name, Fingerprint string }
		c.Bind(&in)
		Permit(c.Exists(`SELECT 1 FROM services s JOIN service_identities i ON i.service_id=s.id
   WHERE s.enabled AND s.name=$1 AND i.cert_fingerprint=$2 AND i.revoked_at IS NULL AND now() BETWEEN i.not_before AND i.expires_at
   AND (s.purpose<>'api' OR EXISTS(SELECT 1 FROM available_modules WHERE id=s.name AND enabled))`, in.Name, in.Fingerprint))
		return M{"allow": true}
	})
}
func saveIdentity(c *C) any {
	var v struct {
		Fingerprint string    `json:"cert_fingerprint"`
		Previous    string    `json:"previous_fingerprint"`
		Subject     string    `json:"cert_subject"`
		Start       time.Time `json:"not_before"`
		End         time.Time `json:"expires_at"`
	}
	if c.R.Method == http.MethodDelete {
		v.Previous = c.Query("previous_fingerprint")
	} else {
		c.Bind(&v)
		if v.Start.IsZero() {
			v.Start = Now()
		}
		Require(fingerprintRE.MatchString(v.Fingerprint) && !v.Start.After(Now()) && v.End.After(Now()) && !strings.Contains(v.Subject, "PRIVATE KEY"), "指纹或证书有效期无效")
	}
	Visible(c.Exists("SELECT 1 FROM services WHERE id=$1 AND enabled AND purpose NOT IN ('gateway','token') FOR UPDATE", c.Resource))
	if c.Exists("SELECT 1 FROM service_identities WHERE service_id=$1", c.Resource) {
		Check(c.Exists(`SELECT 1 FROM (SELECT cert_fingerprint FROM service_identities WHERE service_id=$1
    ORDER BY revoked_at DESC NULLS FIRST LIMIT 1) i WHERE cert_fingerprint=$2`, c.Resource, v.Previous), "原指纹不匹配")
		c.Exec("UPDATE service_identities SET revoked_at=now() WHERE service_id=$1 AND revoked_at IS NULL", c.Resource)
	} else {
		Check(v.Previous == "" && c.R.Method != http.MethodDelete, "尚未登记证书")
	}
	if c.R.Method != http.MethodDelete {
		c.Exec("INSERT INTO service_identities VALUES($1,$2,$3,$4,$5,NULL)", c.Resource, v.Fingerprint, v.Subject, v.Start, v.End)
	}
	return nil
}
