package platform

import (
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"net/url"
	"strings"
	"time"
	_ "time/tzdata"
)

func member(c *C, group, user string, attached bool) {
	g := c.One("SELECT coalesce(leader,'') leader,protected,enabled FROM groups WHERE id=$1 FOR UPDATE", group)
	if !c.Admin {
		Permit(g["leader"] == c.Subject && g["enabled"] == true && !g["protected"].(bool) && user != c.Subject)
		Permit(c.Exists("SELECT 1 FROM access_member WHERE group_id=$1 AND user_id=$2", group, c.Subject))
		Permit(!c.Exists("SELECT 1 FROM bindings WHERE group_id=$1", group))
		Permit(!c.Exists("SELECT 1 FROM users WHERE id=$1 AND admin", user))
	}
	if attached {
		Visible(c.Exists("SELECT 1 FROM users WHERE id=$1 AND enabled", user))
		c.Exec("INSERT INTO access_member(group_id,user_id) VALUES($1,$2) ON CONFLICT DO NOTHING", group, user)
	} else {
		c.Exec("DELETE FROM access_member WHERE group_id=$1 AND user_id=$2", group, user)
		c.Exec("UPDATE groups SET leader=NULL WHERE id=$1 AND leader=$2", group, user)
	}
}

type groupInput struct {
	Name, Kind, Leader, Description string
	Protected                       bool
	Enabled                         *bool
	Members                         *[]string
}

func saveGroup(c *C) any {
	var v groupInput
	c.Bind(&v)
	v.Name = Text(v.Name, 80)
	Require(OneOf(v.Kind, "project", "department", "team"), "组类型无效")
	enabled := v.Enabled == nil || *v.Enabled
	if c.Resource == "" {
		c.Resource = NewID()
		c.Exec(`INSERT INTO groups(id,name,kind,leader,description,protected,enabled)
   VALUES($1,$2,$3,NULLIF($4,''),$5,$6,$7)`, c.Resource, v.Name, v.Kind, v.Leader, v.Description, v.Protected, enabled)
		c.Status = 201
	} else if c.Admin {
		if !enabled {
			Check(!c.Exists("SELECT 1 FROM resources WHERE group_id=$1 AND state<>'retired' UNION ALL SELECT 1 FROM services WHERE group_id=$1 AND enabled", c.Resource), "仍有归属资源或服务，请先移交")
		}
		Visible(c.Exec("UPDATE groups SET name=$1,leader=NULLIF($2,''),description=$3,protected=$4,enabled=$5 WHERE id=$6 AND kind=$7", v.Name, v.Leader, v.Description, v.Protected, enabled, c.Resource, v.Kind) > 0)
	} else {
		Permit(v.Members == nil && v.Leader == c.Subject)
		Permit(c.Exec(`UPDATE groups SET name=$1,description=$2 WHERE id=$3 AND leader=$4 AND enabled AND NOT protected
    AND EXISTS(SELECT 1 FROM access_member WHERE user_id=$4 AND group_id=$3)`, v.Name, v.Description, c.Resource, c.Subject) > 0)
	}
	if v.Members != nil {
		Permit(c.Admin)
		c.Exec("DELETE FROM access_member WHERE group_id=$1", c.Resource)
		for _, user := range *v.Members {
			member(c, c.Resource, user, true)
		}
	}
	if c.Admin && v.Leader != "" {
		member(c, c.Resource, v.Leader, true)
	}
	return M{"id": c.Resource}
}
func saveRole(c *C) any {
	var v struct {
		Name, Description string
		Permissions       []string
	}
	c.Bind(&v)
	v.Name = Text(v.Name, 72)
	Require(!strings.HasPrefix(v.Name, "initial:") && len(v.Permissions) > 0 && len(v.Permissions) <= 500, "角色名或权限数量无效")
	Require(!c.Exists("SELECT unnest($1::text[]) EXCEPT SELECT permission FROM active_permission", v.Permissions), "权限未安装或已停用")
	if c.Resource == "" {
		c.Resource = NewID()
		c.Exec("INSERT INTO roles(id,name,description,permissions) VALUES($1,$2,$3,$4)", c.Resource, v.Name, v.Description, v.Permissions)
		c.Status = 201
	} else {
		Visible(c.Exec("UPDATE roles SET name=$1,description=$2,permissions=$3 WHERE id=$4 AND NOT builtin", v.Name, v.Description, v.Permissions, c.Resource) > 0)
	}
	return M{"id": c.Resource}
}

func safeLink(s string) bool {
	if s == "" {
		return true
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}
func (s *Server) adminRoutes() {
	s.api("GET", "company", loginRequired, "company.read", func(c *C) any { return c.One("SELECT * FROM company") })
	s.api("PUT", "company", adminRequired, "company.update", func(c *C) any {
		var v struct {
			Name, Logo, Timezone, Description string
			Version                           int
		}
		c.Bind(&v)
		_, err := time.LoadLocation(v.Timezone)
		Require(v.Timezone != "" && err == nil && safeLink(v.Logo), "请检查时区和图标地址")
		Check(c.Exec("UPDATE company SET name=$1,logo=$2,timezone=$3,description=$4,version=version+1 WHERE version=$5", Text(v.Name, 100), v.Logo, v.Timezone, v.Description, v.Version) > 0, "公司资料已更新")
		return nil
	})
	s.api("GET", "groups", loginRequired, "group.read", func(c *C) any {
		return c.Rows(`SELECT g.*,ARRAY(SELECT user_id FROM access_member WHERE group_id=g.id ORDER BY user_id) members
   FROM groups g WHERE $1 OR (g.enabled AND EXISTS(SELECT 1 FROM access_member a WHERE a.user_id=$2 AND a.group_id=g.id))
   ORDER BY g.name`, c.Admin, c.Subject)
	})
	s.api("POST", "groups", adminRequired, "group.create", saveGroup)
	s.api("PUT", "groups/{id}", loginRequired, "group.update", saveGroup)
	s.api("PUT", "groups/{id}/members/{user}", loginRequired, "group.member", func(c *C) any {
		var v struct{ Attached bool }
		c.Bind(&v)
		member(c, c.Resource, c.Param("user"), v.Attached)
		return nil
	})
	s.api("GET", "roles", adminRequired, "role.read", func(c *C) any {
		return c.Rows("SELECT * FROM roles WHERE name NOT LIKE 'initial:%' ORDER BY builtin DESC,name")
	})
	s.api("POST", "roles", adminRequired, "role.create", saveRole)
	s.api("PUT", "roles/{id}", adminRequired, "role.update", saveRole)
	s.api("DELETE", "roles/{id}", adminRequired, "role.delete", func(c *C) any {
		Check(!c.Exists("SELECT 1 FROM bindings WHERE role_id=$1", c.Resource), "请先移除授权")
		Visible(c.Exec("DELETE FROM roles WHERE id=$1 AND NOT builtin", c.Resource) > 0)
		return nil
	})
	s.api("GET", "permissions", adminRequired, "permission.list", func(c *C) any { return c.Rows("SELECT permission FROM active_permission ORDER BY permission") })
	s.api("GET", "bindings", adminRequired, "binding.list", func(c *C) any {
		return c.Rows(`SELECT b.*,g.name AS group_name,r.name AS role_name,r.permissions FROM bindings b
   JOIN groups g ON g.id=b.group_id JOIN roles r ON r.id=b.role_id ORDER BY g.name,r.name`)
	})
	s.api("GET", "resources", adminRequired, "resource.list", func(c *C) any {
		return c.Rows("SELECT id,module,resource_type,group_id FROM resources WHERE state='active' ORDER BY created_at DESC")
	})
	s.api("POST", "bindings", adminRequired, "binding.create", func(c *C) any {
		var v struct {
			Group string   `json:"group_id"`
			Role  string   `json:"role_id"`
			Type  string   `json:"resource_type"`
			ID    string   `json:"resource_id"`
			IDs   []string `json:"resource_ids"`
		}
		c.Bind(&v)
		if v.ID != "" {
			v.IDs = append(v.IDs, v.ID)
		}
		Require(len(v.IDs) > 0 && len(v.IDs) <= 500, "请指定 1 至 500 个实际资源")
		Visible(c.Exists("SELECT 1 FROM groups WHERE id=$1 AND enabled FOR UPDATE", v.Group))
		Visible(c.Exists("SELECT 1 FROM roles WHERE id=$1 AND name NOT LIKE 'initial:%' AND name<>'超级管理员'", v.Role))
		ids := []string{}
		for _, rid := range v.IDs {
			Require(IsID(rid), "资源必须为明确的 UUID")
			switch v.Type {
			case "group":
				Visible(rid == v.Group)
			case "connection":
				Visible(c.Exists("SELECT 1 FROM connections WHERE id=$1", rid))
			default:
				Visible(c.Exists("SELECT 1 FROM resources WHERE id=$1 AND resource_type=$2 AND state='active'", rid, v.Type))
			}
			Must(c.Row(`INSERT INTO bindings(group_id,role_id,resource_type,resource_id) VALUES($1,$2,$3,$4)
    ON CONFLICT(group_id,role_id,resource_type,resource_id) DO UPDATE SET role_id=excluded.role_id RETURNING id`, v.Group, v.Role, v.Type, rid).Scan(&c.Resource))
			ids = append(ids, c.Resource)
		}
		c.Status = 201
		return M{"ids": ids, "id": c.Resource}
	})
	s.api("DELETE", "bindings/{id}", adminRequired, "binding.revoke", func(c *C) any {
		Visible(c.Exec("DELETE FROM bindings WHERE id=$1", c.Resource) > 0)
		return nil
	})
	s.api("GET", "access", loginRequired, "access.list", func(c *C) any {
		return c.Rows("SELECT * FROM effective_access WHERE user_id=$1 ORDER BY permission", c.Subject)
	})
	s.api("GET", "initial-policies", adminRequired, "policy.read", func(c *C) any {
		return c.Rows(`SELECT a.permission,coalesce(p.enabled,false) enabled FROM active_permission a LEFT JOIN initial_policy p USING(permission)
   WHERE a.permission LIKE '%.read' AND EXISTS (SELECT 1 FROM active_permission b WHERE b.permission=replace(a.permission,'.read','.create')) ORDER BY a.permission`)
	})
	s.api("PUT", "initial-policies", adminRequired, "policy.update", func(c *C) any {
		var v struct {
			Permission string
			Enabled    bool
		}
		c.Bind(&v)
		Require(strings.HasSuffix(v.Permission, ".read") && len(v.Permission) <= 72 && c.Exists("SELECT 1 FROM active_permission WHERE permission=$1", v.Permission) && c.Exists("SELECT 1 FROM active_permission WHERE permission=$1", strings.TrimSuffix(v.Permission, ".read")+".create"), "需要已登记的读取和创建权限")
		c.Exec("INSERT INTO initial_policy VALUES($1,$2) ON CONFLICT(permission) DO UPDATE SET enabled=excluded.enabled", v.Permission, v.Enabled)
		c.Exec("INSERT INTO roles(name,permissions,builtin) VALUES($1,ARRAY[$2::text],true) ON CONFLICT(name) DO UPDATE SET permissions=excluded.permissions", "initial:"+v.Permission, v.Permission)
		c.Resource = v.Permission
		return nil
	})
	s.api("POST", "module-access", adminRequired, "group.open_modules", openModules)
	s.api("POST", "module-access/actions", adminRequired, "resource.grant", addResourceActions)
	s.api("GET", "navigation", loginRequired, "menu.list", func(c *C) any {
		return c.Rows(`SELECT m.id AS module,m.manifest->>'label' AS module_label,menu->>'path' AS path,menu->>'label' AS label
   FROM available_modules m CROSS JOIN LATERAL jsonb_array_elements(m.manifest->'menus') menu
   JOIN services s ON s.name=m.id
   WHERE m.enabled AND s.enabled AND EXISTS(SELECT 1 FROM effective_access a JOIN service_groups g ON a.group_id=g.group_id
   WHERE g.service_id=s.id AND a.user_id=$1 AND a.permission IN (SELECT jsonb_array_elements_text(menu->'any'))
   AND ((a.permission LIKE '%.create' AND resource_type='group') OR resource_type=split_part(a.permission,'.',2)
     OR (resource_type='group' AND a.permission IN ('alert.alertmanager.read','alert.alertmanager.configure','alert.alertmanager.silence'))))
   ORDER BY (m.manifest->>'order')::int,menu->>'order'`, c.Subject)
	})
	s.settingsRoutes()
}
