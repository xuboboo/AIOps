package platform

import (
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"sort"
	"strings"
)

// Grant only explicitly selected operations to the administrator's own group.
// The resource must be a real, active object. No role is edited or broadened.
func addResourceActions(c *C) any {
	var v struct {
		Group       string   `json:"group_id"`
		Module      string   `json:"module"`
		Kind        string   `json:"resource_type"`
		Resource    string   `json:"resource_id"`
		Permissions []string `json:"permissions"`
	}
	c.Bind(&v)
	Require(IsID(v.Group) && IsID(v.Resource) && len(v.Permissions) > 0 && len(v.Permissions) <= 32, "请选择一个实际资源和需要添加的操作")
	c.Resource = v.Resource
	Require(permissionRE.MatchString(v.Module+"."+v.Kind+".read"), "模块或资源类型无效")
	c.Kind = v.Kind
	Permit(c.Exists(`SELECT 1 FROM groups g JOIN access_member a ON a.group_id=g.id WHERE
   g.id=$1 AND a.user_id=$2 AND g.enabled FOR UPDATE OF g,a`, v.Group, c.Subject))
	Permit(c.Exists(`SELECT 1 FROM available_modules m JOIN services s ON s.name=m.id
   JOIN service_groups sg ON sg.service_id=s.id WHERE m.id=$1 AND m.enabled AND s.enabled
   AND s.purpose='api' AND sg.group_id=$2`, v.Module, v.Group))
	switch v.Kind {
	case "group":
		Permit(v.Group == v.Resource)
	case "connection":
		Permit(c.Exists(`SELECT 1 FROM connections x JOIN connection_refs f ON x.id=f.connection_id
    WHERE x.id=$1 AND x.enabled AND f.consumer=$2 FOR SHARE OF x,f`, v.Resource, v.Module+"/"+v.Group))
	default:
		// Cross-module operations such as collecting from an asset still bind to
		// that exact resource. Every service separately checks its own target IDs.
		Permit(c.Exists(`SELECT 1 FROM resources WHERE id=$1 AND resource_type=$2
   AND group_id=$3 AND state='active' FOR SHARE`, v.Resource, v.Kind, v.Group))
	}
	sort.Strings(v.Permissions)
	for i, p := range v.Permissions {
		Require(permissionRE.MatchString(p) && strings.HasPrefix(p, v.Module+"."+v.Kind+".") && len(p) <= 66 && (i == 0 || p != v.Permissions[i-1]), "请选择与资源类型匹配的操作")
	}
	Require(!c.Exists("SELECT unnest($1::text[]) EXCEPT SELECT permission FROM active_permission", v.Permissions), "操作未注册或模块已停用")
	added := 0
	for _, p := range v.Permissions {
		if c.Exists(`SELECT 1 FROM bindings b JOIN roles r ON r.id=b.role_id
   WHERE b.group_id=$1 AND b.resource_type=$2 AND b.resource_id=$3 AND $4=ANY(r.permissions)`, v.Group, v.Kind, v.Resource, p) {
			continue
		}
		role := NewID()
		name := "单项 · " + p
		if c.Exec(`INSERT INTO roles(id,name,permissions,description) VALUES($1,$2,ARRAY[$3::text],$4) ON CONFLICT(name) DO NOTHING`,
			role, name, p, "按具体对象授予的单项操作，可在组授权中撤销。") > 0 {
			starterAudit(c, "role.create", role)
		} else {
			row := c.One("SELECT id,(permissions=ARRAY[$2::text] AND NOT builtin) AS matches FROM roles WHERE name=$1 FOR UPDATE", name, p)
			Check(row["matches"] == true, "同名角色已修改，请在角色目录中重命名后重试")
			role = row["id"].(string)
		}
		binding := NewID()
		c.Exec("INSERT INTO bindings(id,group_id,role_id,resource_type,resource_id) VALUES($1,$2,$3,$4,$5)", binding, v.Group, role, v.Kind, v.Resource)
		starterAudit(c, "binding.create", binding)
		added++
	}
	return M{"added": added}
}
