package platform

import (
	"fmt"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"strings"
)

func (s *Server) settingsRoutes() {
	s.api("GET", "settings", adminRequired, "settings.read", func(c *C) any {
		var v M
		Must(c.Row("SELECT body||jsonb_build_object('version',version) FROM platform_settings ORDER BY version DESC LIMIT 1").Scan(&v))
		return v
	})
	s.api("GET", "settings/history", adminRequired, "settings.history", func(c *C) any {
		return c.List(c.Rows("SELECT * FROM platform_settings ORDER BY version DESC"))
	})
	save := func(c *C) any {
		c.Exec("SELECT pg_advisory_xact_lock(hashtextextended('platform_settings',0))")
		var current int
		Must(c.Row("SELECT max(version) FROM platform_settings").Scan(&current))
		var body M
		if c.Action == "settings.rollback" {
			var v struct{ Version, Target int }
			c.Bind(&v)
			Check(v.Version == current, "版本冲突，请重新读取")
			Must(c.Row("SELECT body FROM platform_settings WHERE version=$1", v.Target).Scan(&body))
		} else {
			c.Bind(&body)
			if ver, present := body["version"]; present {
				Check(ver == float64(current), "设置已更新，请重新读取")
				delete(body, "version")
			}
			keys := []string{"title", "language", "home", "base_url", "help_url", "copyright", "favicon", "login_background", "maintenance_message"}
			Require(len(body) == len(keys)+1, "请提交完整设置")
			for _, k := range keys {
				str, ok := body[k].(string)
				Require(ok && len(str) <= 512, "设置字段无效")
			}
			_, ok := body["maintenance"].(bool)
			Require(ok && strings.TrimSpace(body["title"].(string)) != "" && strings.HasPrefix(body["home"].(string), "/") && !strings.HasPrefix(body["home"].(string), "//") && !strings.Contains(body["home"].(string), "\\") && OneOf(body["language"].(string), "zh-CN", "en"), "站点设置无效")
			for _, k := range []string{"base_url", "help_url", "favicon", "login_background"} {
				Require(safeLink(body[k].(string)), "地址需使用 HTTPS 且不能携带凭据或参数")
			}
		}
		c.Exec("INSERT INTO platform_settings(version,body,updated_by) VALUES($1,$2,$3)", current+1, body, c.Subject)
		s.config.Notify(c, current+1)
		c.Resource = fmt.Sprint(current + 1)
		return nil
	}
	s.api("PUT", "settings", adminRequired, "settings.update", save)
	s.api("POST", "settings/rollback", adminRequired, "settings.rollback", save)
}
