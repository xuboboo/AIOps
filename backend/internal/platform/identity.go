package platform

import (
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

func unauthOnMissing(err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		Fail(401, "unauthenticated", "登录状态或服务身份无效")
	}
	Must(err)
}
func refreshCookieSecure(r *http.Request) bool {
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "http") {
		return false
	}
	return r.TLS != nil
}
func refreshCookieName(r *http.Request) string {
	if refreshCookieSecure(r) {
		return "__Secure-renew"
	}
	return "aiops-renew"
}
func readRefresh(r *http.Request) (string, bool) {
	for _, name := range []string{refreshCookieName(r), "__Secure-renew", "aiops-renew"} {
		if cookie, err := r.Cookie(name); err == nil && cookie.Value != "" {
			return cookie.Value, true
		}
	}
	return "", false
}
func writeRefresh(c *C, value string, days int) {
	http.SetCookie(c.W, &http.Cookie{Name: refreshCookieName(c.R), Value: value, Path: "/api/v1/auth", HttpOnly: true,
		Secure: refreshCookieSecure(c.R), SameSite: http.SameSiteStrictMode, MaxAge: days * 86400})
}
func clearRefresh(c *C) {
	for _, name := range []string{"__Secure-renew", "aiops-renew"} {
		http.SetCookie(c.W, &http.Cookie{Name: name, Value: "", Path: "/api/v1/auth", HttpOnly: true,
			Secure: name == "__Secure-renew", SameSite: http.SameSiteStrictMode, MaxAge: -1})
	}
}
func passwordChangeAllowed(action string) bool {
	return action == "user.profile" || action == "user.password" || action == "auth.logout"
}
func (s *Server) password(p string) string {
	Require(utf8.RuneCountInString(p) >= s.config.Current().PasswordLength && len(p) <= 72 && strings.TrimSpace(p) == p, "密码至少 12 个字符，最多 72 字节，首尾不能有空格")
	b, err := bcrypt.GenerateFromPassword([]byte(p), 12)
	Must(err)
	return string(b)
}
func issue(c *C) M {
	access, refresh := Secret(), Secret()
	var minutes, days int
	Must(c.Row("SELECT access_minutes,refresh_days FROM session_policy ORDER BY version DESC LIMIT 1").Scan(&minutes, &days))
	until := Now().Add(time.Duration(minutes) * time.Minute)
	if c.Session == "" {
		c.Session = NewID()
		c.Exec(`INSERT INTO sessions(id,user_id,access_hash,refresh_hash,access_until,refresh_until)
  VALUES($1,$2,$3,$4,$5,$6)`, c.Session, c.Subject, Hash(access), Hash(refresh), until, Now().AddDate(0, 0, days))
	} else {
		c.Exec(`UPDATE sessions SET access_hash=$1,refresh_hash=$2,access_until=$3,refresh_until=$4 WHERE id=$5`,
			Hash(access), Hash(refresh), until, Now().AddDate(0, 0, days), c.Session)
	}
	writeRefresh(c, refresh, days)
	c.Resource = c.Session
	audit(c, "allowed")
	return M{"access_token": access, "expires_at": until, "user_id": c.Subject, "session_id": c.Session,
		"must_change_password": c.Exists("SELECT 1 FROM users WHERE id=$1 AND must_change_password", c.Subject)}
}

func (s *Server) identityRoutes() {
	s.api("GET", "auth/options", public, "auth.options", func(c *C) any {
		opts := c.One(`SELECT false oidc,body->>'title' title,body->>'login_background' login_background,body->>'favicon' favicon,
   body->>'copyright' copyright,body->'maintenance' maintenance,body->>'maintenance_message' maintenance_message,
   name company,logo FROM platform_settings,company ORDER BY platform_settings.version DESC LIMIT 1`)
		cookie, ok := readRefresh(c.R)
		opts["renewable"] = ok && c.Exists("SELECT 1 FROM sessions WHERE refresh_hash=$1 AND revoked_at IS NULL AND refresh_until>now()", Hash(cookie))
		return opts
	})
	s.api("POST", "auth/login", public, "auth.login", func(c *C) any {
		var in struct{ Username, Password string }
		c.Bind(&in)
		login := strings.ToLower(strings.TrimSpace(in.Username))
		Require(len(in.Password) <= 72 && len(login) <= 96, "账号或密码格式不正确")
		value := c.TX(func() any {
			var hash string
			var enabled, locked bool
			err := c.Row(`SELECT id,password_hash,admin,enabled,coalesce(locked_until>now(),false)
    FROM users WHERE username=$1 FOR UPDATE`, login).Scan(&c.Subject, &hash, &c.Admin, &enabled, &locked)
			if errors.Is(err, pgx.ErrNoRows) {
				_, _ = bcrypt.GenerateFromPassword([]byte(in.Password), 12)
				return nil
			}
			Must(err)
			if locked || !enabled {
				return nil
			}
			if bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil {
				v := s.config.Current()
				c.Exec(`UPDATE users SET failed=CASE WHEN failed+1>=$2 THEN 0 ELSE failed+1 END,
      locked_until=CASE WHEN failed+1>=$2 THEN now()+make_interval(mins=>$3) ELSE NULL END WHERE id=$1`, c.Subject, v.Failures, v.LockMinutes)
				return nil
			}
			checkMaintenance(c)
			c.Exec("UPDATE users SET last_login=now(),failed=0,locked_until=NULL WHERE id=$1", c.Subject)
			return issue(c)
		})
		if value == nil {
			Fail(401, "login", "账号或密码不正确，或账号不可用")
		}
		return value
	})
	s.api("POST", "auth/refresh", public, "auth.refresh", func(c *C) any {
		cookie, ok := readRefresh(c.R)
		if !ok {
			Fail(401, "expired", "请重新登录")
		}
		return c.TX(func() any {
			unauthOnMissing(c.Row(`SELECT s.id,s.user_id,u.admin FROM sessions s JOIN users u ON u.id=s.user_id
   WHERE refresh_hash=$1 AND revoked_at IS NULL AND refresh_until>now() AND u.enabled FOR UPDATE OF s`, Hash(cookie)).Scan(&c.Session, &c.Subject, &c.Admin))
			checkMaintenance(c)
			return issue(c)
		})
	})
	s.api("POST", "auth/logout", loginRequired, "auth.logout", func(c *C) any {
		c.Exec("UPDATE sessions SET revoked_at=now() WHERE id=$1", c.Session)
		clearRefresh(c)
		return nil
	})
	s.api("GET", "me", loginRequired, "user.profile", func(c *C) any {
		m := c.One("SELECT id,username,display_name,admin,contact,prefs FROM users WHERE id=$1", c.Subject)
		m["must_change_password"] = c.Exists("SELECT 1 FROM users WHERE id=$1 AND must_change_password", c.Subject)
		// Administrative setup links are separate from authorized business navigation.
		if c.Admin {
			m["admin_modules"] = c.Rows(`SELECT id,manifest->>'label' AS label,enabled FROM available_modules
			 WHERE (manifest->>'installed')::boolean ORDER BY (manifest->>'order')::int,id`)
		}
		m["groups"] = c.Rows(`SELECT g.id,g.name,g.kind,g.leader=$1 AS leads FROM groups g JOIN access_member a ON a.group_id=g.id WHERE a.user_id=$1 AND g.enabled ORDER BY g.name`, c.Subject)
		m["company"] = c.One("SELECT * FROM company")
		m["settings"] = c.One("SELECT version,body FROM platform_settings ORDER BY version DESC LIMIT 1")
		return m
	})
	s.api("PUT", "me", loginRequired, "user.preferences", func(c *C) any {
		var in struct {
			Density string
			Theme   string
		}
		c.Bind(&in)
		Require(OneOf(in.Density, "normal", "compact") && OneOf(in.Theme, "light", "dark", "auto"), "不支持的偏好")
		c.Exec("UPDATE users SET prefs=$1 WHERE id=$2", M{"density": in.Density, "theme": in.Theme}, c.Subject)
		return nil
	})
	s.api("PUT", "me/password", loginRequired, "user.password", func(c *C) any {
		var in struct{ Current, Password string }
		c.Bind(&in)
		var hash string
		Must(c.Row("SELECT password_hash FROM users WHERE id=$1 FOR UPDATE", c.Subject).Scan(&hash))
		Permit(bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Current)) == nil)
		Check(in.Current != in.Password, "新密码不能和原密码相同")
		c.Exec("UPDATE users SET password_hash=$1, must_change_password=false WHERE id=$2", s.password(in.Password), c.Subject)
		c.Exec("UPDATE sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL", c.Subject)
		return nil
	})
	s.api("GET", "users/search", loginRequired, "user.search", func(c *C) any {
		return c.List(c.Rows(`SELECT id,username,display_name FROM users u WHERE enabled AND
   ($1 OR u.id=$2 OR EXISTS(SELECT 1 FROM access_member a JOIN access_member b USING(group_id) JOIN groups g ON g.id=a.group_id
    WHERE g.enabled AND a.user_id=$2 AND b.user_id=u.id))
   AND strpos(lower(username||' '||display_name),lower($3))>0 ORDER BY username`, c.Admin, c.Subject, c.Query("q")))
	})
	s.api("GET", "users", adminRequired, "user.list", func(c *C) any {
		return c.List(c.Rows(`SELECT id,username,display_name,contact,enabled,admin,locked_until,last_login,created_at,
   ARRAY(SELECT group_id FROM access_member WHERE user_id=u.id ORDER BY group_id) groups,
   ARRAY(SELECT DISTINCT r.name FROM roles r JOIN bindings b ON b.role_id=r.id JOIN access_member a USING(group_id)
    JOIN groups g ON g.id=a.group_id WHERE g.enabled AND a.user_id=u.id) roles FROM users u
   WHERE strpos(lower(username||' '||display_name),lower($1))>0
   AND ($2='' OR EXISTS(SELECT 1 FROM access_member WHERE group_id=$2 AND user_id=u.id))
   AND ($3='' OR enabled::text=$3) ORDER BY created_at`, c.Query("q"), c.Query("group"), c.Query("enabled")))
	})
	s.api("POST", "users", adminRequired, "user.create", func(c *C) any {
		var v struct {
			Username          string
			Display           string `json:"display_name"`
			Password, Contact string
			Groups            []string
		}
		c.Bind(&v)
		v.Username = strings.ToLower(Text(v.Username, 48))
		Require(safeName.MatchString(v.Username), "账号包含非法字符")
		c.Resource = NewID()
		c.Exec("INSERT INTO users(id,username,display_name,password_hash,contact) VALUES($1,$2,$3,$4,$5)", c.Resource, v.Username, Text(v.Display, 64), s.password(v.Password), v.Contact)
		for _, group := range v.Groups {
			member(c, group, c.Resource, true)
		}
		c.Status = 201
		return M{"id": c.Resource}
	})
	s.api("PUT", "users/{id}", adminRequired, "user.update", func(c *C) any {
		var v struct {
			Display string `json:"display_name"`
			Contact string
			Enabled bool
			Groups  *[]string
		}
		c.Bind(&v)
		Visible(c.Exec(`UPDATE users SET display_name=$1,contact=$2,enabled=$3 WHERE id=$4 AND NOT admin`, Text(v.Display, 64), v.Contact, v.Enabled, c.Resource) > 0)
		if !v.Enabled {
			revokeUser(c, c.Resource)
		}
		if v.Groups != nil {
			c.Exec("DELETE FROM access_member WHERE user_id=$1", c.Resource)
			for _, group := range *v.Groups {
				member(c, group, c.Resource, true)
			}
		}
		return nil
	})
	s.api("POST", "users/{id}/unlock", adminRequired, "user.unlock", func(c *C) any {
		Visible(c.Exec("UPDATE users SET failed=0,locked_until=NULL WHERE id=$1", c.Resource) > 0)
		return nil
	})
	s.api("POST", "users/{id}/reset", adminRequired, "user.reset", func(c *C) any {
		var v struct{ Password string }
		c.Bind(&v)
		Visible(c.Exec("UPDATE users SET password_hash=$1,failed=0,locked_until=NULL WHERE id=$2 AND NOT admin", s.password(v.Password), c.Resource) > 0)
		revokeUser(c, c.Resource)
		return nil
	})
	s.api("GET", "sessions", loginRequired, "session.list", func(c *C) any {
		return c.List(c.Rows(`SELECT s.id,u.username,s.user_id,s.issued_at,s.access_until,s.refresh_until,s.id=$3 current
   FROM sessions s JOIN users u ON u.id=s.user_id WHERE ($1 OR s.user_id=$2) AND revoked_at IS NULL
   AND refresh_until>now() ORDER BY issued_at DESC`, c.Admin, c.Subject, c.Session))
	})
	s.api("DELETE", "sessions/{id}", loginRequired, "session.revoke", func(c *C) any {
		Visible(c.Exec("UPDATE sessions SET revoked_at=now() WHERE id=$1 AND ($2 OR user_id=$3)", c.Resource, c.Admin, c.Subject) > 0)
		return nil
	})
	s.api("GET", "session-policy", adminRequired, "session.policy", func(c *C) any {
		return c.List(c.Rows("SELECT * FROM session_policy ORDER BY version DESC"))
	})
	s.api("PUT", "session-policy", adminRequired, "session.policy", func(c *C) any {
		var v struct {
			Version int
			Minutes int `json:"access_minutes"`
			Days    int `json:"refresh_days"`
		}
		c.Bind(&v)
		Require(v.Minutes >= 5 && v.Minutes <= 1440 && v.Days >= 1 && v.Days <= 30, "会话有效期超出范围")
		n := c.Exec(`INSERT INTO session_policy SELECT version+1,$1,$2,$3,now() FROM
   (SELECT max(version) AS version FROM session_policy) latest WHERE version=$4`, v.Minutes, v.Days, c.Subject, v.Version)
		Check(n > 0, "版本已更新，请刷新")
		c.Resource = fmt.Sprint(v.Version + 1)
		return nil
	})
}
func revokeUser(c *C, id string) {
	c.Exec("UPDATE sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL", id)
	c.Exec("UPDATE tokens SET revoked_at=now() WHERE owner_id=$1 AND revoked_at IS NULL AND service_id IS NULL", id)
}
