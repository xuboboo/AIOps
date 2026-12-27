package platform

import (
	. "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"strings"
)

func validGroup(c *C, g string) bool {
	return c.Exists(`SELECT 1 FROM service_groups s JOIN access_member a USING(group_id) JOIN groups g ON g.id=a.group_id
 WHERE g.enabled AND a.user_id=$1 AND s.service_id=$2 AND a.group_id=$3`, c.Subject, c.Service, g)
}
func validateItem(c *C, it Item) {
	parts := strings.Split(it.Permission, ".")
	Require(permissionRE.MatchString(it.Permission) && len(it.ID) <= 96 && safeName.MatchString(it.ID), "需要有效的权限与具体资源 ID")
	Permit(parts[0] == c.Peer)
	Require(parts[1] == it.Type || (it.Type == "group" && (parts[2] == "create" || globalGroupPermission(it.Permission))), "权限与资源类型不一致")
}

// Alertmanager runs as one managed instance, so its read/configure/silence
// capabilities have no per-record resource to bind. These exact permissions
// are the only non-create capabilities that may be evaluated on a group
// resource. They still require a role bound to that group and the regular
// service scope; no other module or action is widened by this exception.
func globalGroupPermission(permission string) bool {
	switch permission {
	case "alert.alertmanager.read", "alert.alertmanager.configure", "alert.alertmanager.silence":
		return true
	default:
		return false
	}
}

// A row of effective_access always joins the action and scope on the same binding.
// The join to service_groups is deliberately independent of user membership.
func decisions(c *C, items []Item) []Decision {
	Require(len(items) > 0 && len(items) <= 1000, "授权项数量无效")
	for _, it := range items {
		validateItem(c, it)
	}
	rows := c.Rows(`WITH wanted AS (
  SELECT ord::int n,it->>'permission' perm,it->>'resource_type' kind,it->>'resource_id' rid
  FROM jsonb_array_elements($1::jsonb) WITH ORDINALITY AS v(it,ord)
 ), grants AS (
  SELECT a.* FROM effective_access a JOIN service_groups g ON g.group_id=a.group_id
  WHERE g.service_id=$2 AND a.user_id=$3
 )
 SELECT w.n,coalesce(x.group_id,'') AS owner,
 coalesce(array_agg(DISTINCT a.group_id ORDER BY a.group_id) FILTER (WHERE a.group_id IS NOT NULL),'{}'::text[]) AS gids
 FROM wanted w LEFT JOIN resources x ON x.id=w.rid AND x.state='active'
 LEFT JOIN grants a ON a.permission=w.perm AND a.resource_id=w.rid AND a.resource_type=w.kind
 GROUP BY w.n,x.group_id ORDER BY w.n`, items, c.Service, c.Subject)
	out := make([]Decision, len(items))
	for i, r := range rows {
		var groups []string
		switch v := r["gids"].(type) {
		case []string:
			groups = v
		case []any:
			for _, g := range v {
				groups = append(groups, g.(string))
			}
		}
		out[i] = Decision{Subject: c.Subject, Request: c.ID, Allow: len(groups) > 0, Groups: groups}
		if len(groups) > 0 {
			out[i].Group = groups[0]
			out[i].Owner = r["owner"].(string)
		}
	}
	return out
}
func joint(c *C, items []Item, group string) Decision {
	ds := decisions(c, items)
	first := ds[0]
	var common []string
	for _, g := range first.Groups {
		if group != "" && g != group {
			continue
		}
		covered := true
		for _, d := range ds[1:] {
			if !slices.Contains(d.Groups, g) {
				covered = false
				break
			}
		}
		if covered {
			common = append(common, g)
		}
	}
	Permit(len(common) > 0)
	first.Group = common[0]
	first.Groups = common
	return first
}
func requireGroupAction(c *C, group, perm, typ, id string) {
	joint(c, []Item{{Permission: perm, Type: typ, ID: id}}, group)
}
func (s *Server) accessRoutes() {
	s.internal("subject", serviceUser, "subject.read", func(c *C) any {
		var groups []string
		Must(c.Row(`SELECT ARRAY(SELECT g.id FROM groups g JOIN access_member m ON m.group_id=g.id
   JOIN service_groups s ON s.group_id=g.id WHERE g.enabled AND m.user_id=$1 AND s.service_id=$2 ORDER BY g.id)`, c.Subject, c.Service).Scan(&groups))
		var receipt string
		Must(c.Row("INSERT INTO audit_subject(service_id,request_id,actor) VALUES($1,$2,$3) RETURNING receipt", c.Service, c.ID, c.Subject).Scan(&receipt))
		return Identity{Subject: c.Subject, Groups: groups, Receipt: receipt}
	})
	s.internal("groups/validate", serviceUser, "group.validate", func(c *C) any {
		var v struct {
			Group string `json:"group_id"`
		}
		c.Bind(&v)
		Visible(validGroup(c, v.Group))
		return M{"valid": true, "subject": c.Subject, "group_id": v.Group}
	})
	s.internal("authorize", serviceUser, "resource.authorize", func(c *C) any {
		var v struct {
			Permission string
			Resource   struct{ Type, ID string }
		}
		c.Bind(&v)
		c.Resource = v.Resource.ID
		c.Kind = v.Resource.Type
		return joint(c, []Item{{Permission: v.Permission, Type: v.Resource.Type, ID: v.Resource.ID}}, "")
	})
	for _, op := range []string{"joint", "batch"} {
		s.internal("resources/"+op, serviceUser, "resource."+op, func(c *C) any {
			var v struct{ Items []Item }
			c.Bind(&v)
			Require(len(v.Items) <= 500, "批量最多 500 项")
			if op == "batch" {
				return M{"decisions": decisions(c, v.Items), "subject": c.Subject}
			}
			return joint(c, v.Items, "")
		})
	}
	for _, op := range []string{"prepare", "confirm", "cancel", "retire", "transfer"} {
		s.internal("resources/"+op, serviceUser, "resource."+op, func(c *C) any {
			var v Resource
			c.Bind(&v)
			Require(IsID(v.ID) && IsID(v.Group) && safeName.MatchString(v.Type), "需要有效资源和归属组")
			c.Resource = v.ID
			c.Kind = v.Type
			return c.TX(func() any {
				state := resourceChange(c, v, op)
				audit(c, "allowed")
				return M{"resource_id": v.ID, "state": state, "subject": c.Subject}
			})
		})
	}
}
func resourceChange(c *C, v Resource, op string) string {
	prefix := c.Peer + "." + v.Type + "."
	permitCreate := func(group string) {
		Permit(validGroup(c, group))
		requireGroupAction(c, group, prefix+"create", "group", group)
		Permit(c.Exists("SELECT 1 FROM initial_policy WHERE permission=$1 AND enabled", prefix+"read"))
	}
	bindRead := func(group string) {
		n := c.Exec(`INSERT INTO bindings(group_id,role_id,resource_type,resource_id)
   SELECT $1,id,$2,$3 FROM roles WHERE name='initial:'||$4 AND permissions=ARRAY[$4::text]
   ON CONFLICT(group_id,role_id,resource_type,resource_id) DO UPDATE SET resource_id=excluded.resource_id`, group, v.Type, v.ID, prefix+"read")
		Permit(n > 0)
	}
	if op == "prepare" {
		permitCreate(v.Group)
		added := c.Exec(`INSERT INTO resources(id,module,resource_type,group_id,creator,service_id,state)
    VALUES($1,$2,$3,$4,$5,$6,'pending') ON CONFLICT DO NOTHING`, v.ID, c.Peer, v.Type, v.Group, c.Subject, c.Service)
		if added > 0 {
			return "pending"
		}
	}
	var state, owner, creator string
	var fresh bool
	Must(c.Row(`SELECT state,group_id,creator,created_at>now()-interval '15 minutes'
   FROM resources WHERE id=$1 AND module=$2 AND resource_type=$3 AND service_id=$4 FOR UPDATE`, v.ID, c.Peer, v.Type, c.Service).Scan(&state, &owner, &creator, &fresh))
	Permit(owner == v.Group)
	switch op {
	case "prepare", "confirm":
		Permit(creator == c.Subject)
		if state == "active" {
			requireGroupAction(c, owner, prefix+"read", v.Type, v.ID)
			return state
		}
		Check(state == "pending" && fresh, "资源登记已失效")
		if op == "prepare" {
			return state
		}
		permitCreate(owner)
		bindRead(owner)
		c.Exec("UPDATE resources SET state='active' WHERE id=$1", v.ID)
		requireGroupAction(c, owner, prefix+"read", v.Type, v.ID)
		return "active"
	case "transfer":
		Check(state == "active" && owner != v.Target, "资源未激活或目标组未变化")
		requireGroupAction(c, owner, prefix+"transfer", v.Type, v.ID)
		permitCreate(v.Target)
		c.Exec("DELETE FROM bindings WHERE resource_id=$1 AND group_id=$2", v.ID, owner)
		c.Exec("UPDATE resources SET group_id=$1 WHERE id=$2", v.Target, v.ID)
		bindRead(v.Target)
		return "active"
	case "cancel":
		Permit(creator == c.Subject)
		Check(state == "pending" || state == "retired", "已激活的对象必须走退役流程")
	case "retire":
		if state == "retired" {
			return state
		}
		Check(state == "active", "资源未激活")
		requireGroupAction(c, owner, prefix+"delete", v.Type, v.ID)
	}
	c.Exec("UPDATE resources SET state='retired' WHERE id=$1", v.ID)
	c.Exec("DELETE FROM bindings WHERE resource_id=$1", v.ID)
	c.Exec("UPDATE tokens SET revoked_at=now() WHERE resource_id=$1", v.ID)
	return "retired"
}
