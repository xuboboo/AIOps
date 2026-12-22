package platform

import (
	"context"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"net/http"
	"strings"
	"sync"
	"time"
)

func (s *Server) systemRoutes() {
	s.api("GET", "module-catalog", adminRequired, "catalog.read", func(c *C) any {
		return M{"catalog": c.One("SELECT * FROM active_module_catalog"), "modules": c.Rows("SELECT * FROM available_modules ORDER BY id")}
	})
	s.route("GET /internal/platform/v1/routes", serviceRequired, "catalog.routes", func(c *C) any {
		Permit(c.Peer == "gateway")
		return c.Rows("SELECT id,manifest->'port' AS port,manifest->'callbacks' AS callbacks FROM available_modules WHERE enabled")
	})
	s.api("PUT", "modules/{id}", adminRequired, "module.toggle", func(c *C) any {
		var in struct{ Enabled bool }
		c.Bind(&in)
		id := c.Resource
		Visible(c.Exists("SELECT 1 FROM available_modules WHERE id=$1 AND (manifest->>'installed')::boolean", id))
		c.Exec("LOCK TABLE module_state IN SHARE ROW EXCLUSIVE MODE")
		if in.Enabled {
			Check(!c.Exists(`SELECT 1 FROM available_modules m CROSS JOIN LATERAL jsonb_array_elements_text(m.manifest->'requires') d
    WHERE m.id=$1 AND NOT EXISTS(SELECT 1 FROM available_modules WHERE id=d AND enabled)`, id), "请先启用所需依赖")
		} else {
			Check(!c.Exists("SELECT 1 FROM available_modules WHERE enabled AND manifest->'requires' ? $1", id), "有启用的模块依赖此服务")
			Check(!c.Exists("SELECT 1 FROM dispatch WHERE module=$1 AND state IN ('running','unknown','cancelling')", id), "仍有执行中的任务或结果待核验")
			c.Exec("UPDATE dispatch SET state='denied',updated_at=now(),completed_at=now(),failure='module_disabled' WHERE module=$1 AND state='waiting'", id)
			c.Exec("UPDATE delegations SET revoked_at=now() WHERE service_id=(SELECT id FROM services WHERE name=$1) AND revoked_at IS NULL", id)
		}
		c.Exec("UPDATE module_state SET enabled=$1 WHERE module=$2", in.Enabled, id)
		return nil
	})
	s.api("GET", "status", adminRequired, "system.status", func(c *C) any {
		modules := c.Rows("SELECT id,enabled,manifest->>'label' AS label,manifest->'requires' AS requires FROM available_modules ORDER BY id")
		var wg sync.WaitGroup
		for _, m := range modules {
			if m["enabled"] != true {
				m["state"] = "disabled"
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(c, 2*time.Second)
				defer cancel()
				req, _ := http.NewRequestWithContext(ctx, "GET", "https://"+m["id"].(string)+":8080/readyz", nil)
				m["state"] = "unavailable"
				res, err := s.client.Do(req)
				if err == nil {
					res.Body.Close()
					if res.StatusCode == 200 {
						m["state"] = "ready"
					}
				}
			}()
		}
		wg.Wait()
		return M{"modules": modules, "database": c.One("SELECT current_setting('server_version') version, pg_database_size(current_database()) bytes"), "settings": s.config.Current().Settings, "time": Now()}
	})
	s.api("GET", "nodes", adminRequired, "node.list", func(c *C) any {
		return c.Rows(`SELECT n.*, coalesce(heartbeat>now()-make_interval(secs=>$1),false) AS online,
  (SELECT count(*) FROM dispatch d WHERE d.node_id=n.id AND d.state IN ('running','cancelling','unknown')) running FROM execution_nodes n ORDER BY n.name`, s.config.Current().Heartbeat)
	})
	s.api("POST", "nodes", adminRequired, "node.register", func(c *C) any {
		var v struct {
			Name, Service, Pool, Region string
			Capabilities, Targets       []string
			Capacity                    int
		}
		c.Bind(&v)
		Require(OneOf(v.Pool, "ops", "build", "release") && v.Capacity > 0 && v.Capacity <= 128 && len(v.Targets) > 0 && len(v.Capabilities) > 0, "需要用途、容量、能力和精确范围")
		for _, cap := range v.Capabilities {
			Require(safeName.MatchString(cap), "能力格式错误")
		}
		for _, id := range v.Targets {
			Require(IsID(id), "节点不支持通配范围")
		}
		c.Resource = NewID()
		Visible(c.Exec(`INSERT INTO execution_nodes(id,service_id,name,pool,region,capabilities,targets,capacity)
   SELECT $1,id,$2,$3,$4,$5,$6,$7 FROM services WHERE name=$8 AND enabled AND purpose=$3`, c.Resource, Text(v.Name, 80), v.Pool, Text(v.Region, 80), v.Capabilities, v.Targets, v.Capacity, v.Service) > 0)
		c.Status = 201
		return M{"id": c.Resource}
	})
	s.api("PUT", "nodes/{id}", adminRequired, "node.toggle", func(c *C) any {
		var v struct{ Enabled bool }
		c.Bind(&v)
		Visible(c.Exec("UPDATE execution_nodes SET enabled=$1 WHERE id=$2", v.Enabled, c.Resource) > 0)
		if !v.Enabled {
			c.Exec("UPDATE dispatch SET state='denied',completed_at=now(),updated_at=now(),failure='node_disabled' WHERE node_id=$1 AND state='waiting'", c.Resource)
		}
		return nil
	})
	s.api("PUT", "nodes/{id}/scope", adminRequired, "node.scope", func(c *C) any {
		var v struct {
			Targets      []string
			Capabilities []string
			Capacity     int
			Region       string
		}
		c.Bind(&v)
		Require(len(v.Targets) > 0 && len(v.Capabilities) > 0 && v.Capacity > 0 && v.Capacity <= 128, "需要明确的目标、容量和能力")
		for _, id := range v.Targets {
			Require(IsID(id), "节点只能登记确切目标")
		}
		for _, cap := range v.Capabilities {
			Require(safeName.MatchString(cap), "能力格式错误")
		}
		Check(c.Exec(`UPDATE execution_nodes SET targets=$1,capabilities=$2,region=$3,capacity=$4
          WHERE id=$5 AND NOT enabled AND NOT EXISTS(SELECT 1 FROM dispatch WHERE node_id=$5 AND state IN ('running','unknown','cancelling','waiting'))`, v.Targets, v.Capabilities, Text(v.Region, 80), v.Capacity, c.Resource) > 0, "请先停用并清理在途任务")
		return nil
	})
	s.internal("nodes/heartbeat", serviceRequired, "node.heartbeat", func(c *C) any {
		var v struct {
			Version, OS, Arch string
			Tools             map[string]string
		}
		c.Bind(&v)
		Require(len(JSON(v.Tools)) < 1024, "工具清单过大")
		rows := c.Rows(`UPDATE execution_nodes SET heartbeat=now(),version=$1,os=$2,arch=$3,tools=$4
   WHERE service_id=$5 RETURNING id,pool,enabled,region,capacity,capabilities`, v.Version, v.OS, v.Arch, v.Tools, c.Service)
		if len(rows) == 0 {
			return M{"enabled": false, "state": "unregistered"}
		}
		return rows[0]
	})
	s.api("GET", "runtime-config", adminRequired, "config.read", func(c *C) any { return c.Rows("SELECT * FROM runtime_config ORDER BY version DESC") })
	s.api("PUT", "runtime-config", adminRequired, "config.write", func(c *C) any {
		var v struct {
			Version, Target int
			Body            M
		}
		c.Bind(&v)
		if v.Target > 0 {
			Must(c.Row("SELECT body FROM runtime_config WHERE version=$1", v.Target).Scan(&v.Body))
		}
		var cfg Runtime
		Decode(JSON(v.Body), &cfg)
		cfg.Version = 1
		cfg.Settings = 1
		Require(cfg.Valid() && !cfg.ExternalModels, "运行配置不合法")
		for k := range v.Body {
			Require(!strings.EqualFold(k, "version") && !strings.EqualFold(k, "settings"), "版本由服务维护")
		}
		Check(c.Exec(`INSERT INTO runtime_config(version,body,updated_by)
    SELECT $1::bigint+1,$2,$3 WHERE (SELECT max(version) FROM runtime_config)=$1`, v.Version, v.Body, c.Subject) > 0, "版本已变化")
		s.config.Notify(c, v.Version+1)
		return nil
	})
}
