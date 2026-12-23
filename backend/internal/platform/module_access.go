package platform

import (
	"sort"
	"strings"

	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

// Starter grants are opt-in. A catalog install must never call this handler.
// Only a matching create/read pair or a limited group-level operation qualifies.
func starterPermission(permission string) bool {
	if !permissionRE.MatchString(permission) {
		return false
	}
	parts := strings.Split(permission, ".")
	if parts[0] == "platform" {
		return false
	}
	if parts[1] == "group" {
		return OneOf(parts[2], "jobs", "pipelines", "analyze", "apply")
	}
	return parts[2] == "create"
}

func starterAudit(c *C, action, id string) {
	c.Exec(`INSERT INTO platform_business_audit(request_id,module,service_id,actor,action,resource_type,resource_id,result)
 VALUES($1,'platform',$2,$3,$4,split_part($4,'.',1),$5,'allowed')`, c.ID, c.Service, c.Subject, action, id)
}

// The API wrapper runs every change and its audit in the same transaction.
// Replaying the same selection reuses bindings. Never mutate a custom role,
// add service scopes, or expand access to existing resources.
func openModules(c *C) any {
	var v struct {
		Group       string   `json:"group_id"`
		Permissions []string `json:"permissions"`
		FirstRead   []string `json:"first_read"`
	}
	c.Bind(&v)
	Require(IsID(v.Group) && len(v.Permissions) > 0 && len(v.Permissions) <= 128 && len(v.FirstRead) <= 128, "请选择组和业务模块")
	c.Resource = v.Group
	Permit(c.Exists(`SELECT 1 FROM groups g JOIN access_member a ON a.group_id=g.id
 WHERE g.id=$1 AND a.user_id=$2 AND g.enabled FOR UPDATE OF g,a`, v.Group, c.Subject))
	groups := map[string][]string{}
	modules := []string{}
	reads := []string{}
	sort.Strings(v.Permissions)
	for i, p := range v.Permissions {
		Require(starterPermission(p) && (i == 0 || p != v.Permissions[i-1]), "入门权限无效或重复")
		module := strings.Split(p, ".")[0]
		if _, ok := groups[module]; !ok {
			Permit(c.Exists(`SELECT 1 FROM available_modules m JOIN services s ON s.name=m.id
    JOIN service_groups sg ON sg.service_id=s.id WHERE m.id=$1 AND m.enabled AND s.enabled
    AND s.purpose='api' AND sg.group_id=$2`, module, v.Group))
			modules = append(modules, module)
		}
		groups[module] = append(groups[module], p)
		if strings.HasSuffix(p, ".create") {
			reads = append(reads, strings.TrimSuffix(p, ".create")+".read")
		}
	}
	sort.Strings(v.FirstRead)
	sort.Strings(reads)
	Require(len(reads) == len(v.FirstRead), "请确认对应的首次读取策略")
	for i, p := range reads {
		Require(p == v.FirstRead[i], "首次读取策略与新建权限不匹配")
	}
	Require(!c.Exists("SELECT unnest($1::text[]) EXCEPT SELECT permission FROM active_permission", append(v.Permissions, reads...)), "权限未安装或模块已停用")
	for _, p := range reads {
		if c.Exec(`INSERT INTO initial_policy VALUES($1,true) ON CONFLICT(permission) DO UPDATE SET enabled=true WHERE NOT initial_policy.enabled`, p) > 0 {
			starterAudit(c, "policy.update", p)
		}
		c.Exec(`INSERT INTO roles(name,permissions,builtin) VALUES($1,ARRAY[$2::text],true)
  ON CONFLICT(name) DO UPDATE SET permissions=excluded.permissions WHERE roles.builtin AND roles.permissions<>excluded.permissions`, "initial:"+p, p)
	}
	for _, module := range modules {
		label := c.One("SELECT manifest->>'label' AS label FROM available_modules WHERE id=$1 AND enabled", module)["label"].(string)
		name := "入门 · " + label + " (" + module + ")"
		id := NewID()
		if c.Exec("INSERT INTO roles(id,name,permissions,description) VALUES($1,$2,$3,$4) ON CONFLICT(name) DO NOTHING",
			id, name, groups[module], "由业务入口向导创建。仅对已授权的组生效。") > 0 {
			starterAudit(c, "role.create", id)
		} else {
			row := c.One("SELECT id, (permissions=$2::text[] AND NOT builtin) AS matches FROM roles WHERE name=$1 FOR UPDATE", name, groups[module])
			Check(row["matches"] == true, "同名角色权限不同，请在角色目录中重命名原角色后重试")
			id = row["id"].(string)
		}
		binding := NewID()
		if c.Exec(`INSERT INTO bindings(id,group_id,role_id,resource_type,resource_id)
   VALUES($1,$2,$3,'group',$2) ON CONFLICT(group_id,role_id,resource_type,resource_id) DO NOTHING`, binding, v.Group, id) > 0 {
			starterAudit(c, "binding.create", binding)
		}
	}
	return M{"modules": modules, "group_id": v.Group}
}
