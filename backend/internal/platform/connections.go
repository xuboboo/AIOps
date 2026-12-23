package platform

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"github.com/jackc/pgx/v5"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type target struct {
	ID, Name, Group, Provider, Host, Login, DB, Health, Credential, CA string
	Cipher                                                             []byte
	Port, Version                                                      int
	Expires                                                            time.Time
	Healthy                                                            *bool
}

func lookup(c *C, id string) target {
	var t target
	Must(c.Row(`SELECT co.id,co.name,k.group_id,t.provider,t.host,t.port,coalesce(t.login,''),coalesce(t.dbname,''),t.health_path,
   k.id,t.ca_pem,k.cipher,k.version,k.expires_at,CASE WHEN co.tested_version=k.version THEN co.healthy END
   FROM connections co JOIN connection_target t ON t.id=co.target_id JOIN credentials k ON k.id=t.credential_id
   WHERE co.id=$1 AND co.enabled AND t.enabled AND k.revoked_at IS NULL AND k.expires_at>now()`, id).
		Scan(&t.ID, &t.Name, &t.Group, &t.Provider, &t.Host, &t.Port, &t.Login, &t.DB, &t.Health, &t.Credential, &t.CA, &t.Cipher, &t.Version, &t.Expires, &t.Healthy))
	return t
}
func (s *Server) probe(c *C, t target, size bool) (bool, int64) {
	return s.probeWithStatus(c, t, size, nil)
}

func (s *Server) probeWithStatus(c *C, t target, size bool, status M) (bool, int64) {
	ctx, cancel := context.WithTimeout(c, 5*time.Second)
	defer cancel()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(t.CA)) {
		return false, 0
	}
	cfg := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12, ServerName: t.Host}
	secret := s.open(t.Credential, t.Cipher)
	defer clear(secret)
	if t.Provider == "postgres" {
		config, err := pgx.ParseConfig("sslmode=verify-full")
		if err != nil {
			return false, 0
		}
		config.Host = t.Host
		config.Port = uint16(t.Port)
		config.User = t.Login
		config.Password = string(secret)
		config.Database = t.DB
		config.TLSConfig = cfg
		config.Fallbacks = nil
		conn, err := pgx.ConnectConfig(ctx, config)
		if err != nil {
			return false, 0
		}
		defer conn.Close(ctx)
		if status != nil {
			var version string
			var replica bool
			var bytes, active, total, deadlocks, uptime int64
			err = conn.QueryRow(ctx, `SELECT current_setting('server_version'),pg_is_in_recovery(),pg_database_size(current_database()),
     (SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND state='active' AND pid<>pg_backend_pid()),
     numbackends,deadlocks,extract(epoch FROM now()-pg_postmaster_start_time())::bigint
     FROM pg_stat_database WHERE datname=current_database()`).Scan(&version, &replica, &bytes, &active, &total, &deadlocks, &uptime)
			if err != nil {
				return false, 0
			}
			status["version"], status["replica"], status["bytes"] = version, replica, bytes
			status["active"], status["connections"], status["deadlocks"], status["uptime_seconds"] = active, total, deadlocks, uptime
			return true, bytes
		}
		if size {
			var n int64
			err = conn.QueryRow(ctx, "SELECT pg_database_size(current_database())").Scan(&n)
			return err == nil, n
		}
		return conn.Ping(ctx) == nil, 0
	}
	if size {
		return false, 0
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://"+net.JoinHostPort(t.Host, strconv.Itoa(t.Port))+t.Health, nil)
	if err != nil {
		return false, 0
	}
	switch t.Provider {
	case "prometheus", "langfuse":
		req.SetBasicAuth(t.Login, string(secret))
	case "signoz":
		req.Header.Set("SIGNOZ-API-KEY", string(secret))
	default:
		req.Header.Set("Authorization", "Bearer "+string(secret))
	}
	res, err := client.Do(req)
	if err != nil {
		return false, 0
	}
	defer res.Body.Close()
	return res.StatusCode >= 200 && res.StatusCode < 300, 0
}
func (s *Server) connectionRoutes() {
	s.api("GET", "connection-targets", adminRequired, "connection.targets", func(c *C) any {
		return c.Rows(`SELECT t.id,t.name,t.provider,t.enabled,t.credential_id FROM connection_target t
   JOIN credentials k ON k.id=t.credential_id JOIN access_member a ON a.group_id=k.group_id WHERE a.user_id=$1 ORDER BY t.name`, c.Subject)
	})
	s.api("GET", "connections", adminRequired, "connection.read", func(c *C) any {
		return c.Rows(`SELECT co.id,co.name,co.target_id,t.name target_name,t.provider,co.category,co.enabled,co.description,
   co.tested_at,CASE WHEN co.tested_version=k.version AND k.revoked_at IS NULL AND k.expires_at>now() AND t.enabled AND co.enabled THEN co.healthy END AS healthy,
   array(SELECT consumer FROM connection_refs WHERE connection_id=co.id) AS refs
   FROM connections co JOIN connection_target t ON t.id=co.target_id JOIN credentials k ON k.id=t.credential_id ORDER BY co.name`)
	})
	s.api("POST", "connections", adminRequired, "connection.create", func(c *C) any {
		var v struct {
			Name, Category, Description string
			Target                      string `json:"target_id"`
		}
		c.Bind(&v)
		Require(OneOf(v.Category, "storage", "model", "message", "observability", "other"), "不支持的连接分类")
		var k string
		Must(c.Row("SELECT credential_id FROM connection_target WHERE enabled AND id=$1", v.Target).Scan(&k))
		credentialAccess(c, k, "")
		c.Resource = NewID()
		c.Status = 201
		c.Exec("INSERT INTO connections(id,name,category,target_id,description) VALUES($1,$2,$3,$4,$5)", c.Resource, Text(v.Name, 80), v.Category, v.Target, v.Description)
		return M{"id": c.Resource}
	})
	s.api("PUT", "connections/{id}", adminRequired, "connection.update", func(c *C) any {
		var v struct{ Enabled bool }
		c.Bind(&v)
		Visible(c.Exec("UPDATE connections SET enabled=$1,healthy=NULL WHERE id=$2", v.Enabled, c.Resource) > 0)
		if !v.Enabled {
			c.Exec("UPDATE leases SET revoked_at=now() WHERE connection_id=$1", c.Resource)
		}
		return nil
	})
	s.api("DELETE", "connections/{id}", adminRequired, "connection.remove", func(c *C) any {
		Visible(c.Exists("SELECT 1 FROM connections WHERE id=$1 FOR UPDATE", c.Resource))
		Check(!c.Exists("SELECT 1 FROM connection_refs WHERE connection_id=$1 UNION ALL SELECT 1 FROM model_versions WHERE connection_id=$1", c.Resource), "该连接仍有引用")
		c.Exec("DELETE FROM leases WHERE connection_id=$1", c.Resource)
		c.Exec("DELETE FROM bindings WHERE resource_type='connection' AND resource_id=$1", c.Resource)
		c.Exec("DELETE FROM connections WHERE id=$1", c.Resource)
		return nil
	})
	s.api("POST", "connections/{id}/database-status", adminRequired, "connection.database_status", func(c *C) any {
		t := lookup(c, c.Resource)
		credentialAccess(c, t.Credential, t.Group)
		Require(t.Provider == "postgres", "仅支持 PostgreSQL 连接")
		result := M{}
		ok, _ := s.probeWithStatus(c, t, false, result)
		if !ok {
			Fail(503, "unavailable", "无法读取数据库状态，请核对 TLS、凭据及统计视图权限")
		}
		result["checked_at"] = Now()
		return result
	})
	s.api("POST", "connections/{id}/test", adminRequired, "connection.test", func(c *C) any {
		t := lookup(c, c.Resource)
		credentialAccess(c, t.Credential, t.Group)
		ok, _ := s.probe(c, t, false)
		c.Exec("UPDATE connections SET healthy=$1,tested_version=$2,tested_at=now() WHERE id=$3", ok, t.Version, t.ID)
		return M{"healthy": ok}
	})
	s.api("PUT", "connections/{id}/references", adminRequired, "connection.reference", func(c *C) any {
		var v struct {
			Consumer string
			Attached bool
		}
		c.Bind(&v)
		mod, p, found := strings.Cut(v.Consumer, "/")
		Require(found && safeName.MatchString(p) && safeName.MatchString(mod), "需要模块/引用标识")
		if v.Attached {
			Permit(c.Exists("SELECT 1 FROM available_modules WHERE id=$1 AND enabled", mod))
			Visible(c.Exists("SELECT 1 FROM connections WHERE enabled AND id=$1 FOR UPDATE", c.Resource))
			c.Exec("INSERT INTO connection_refs VALUES($1,$2) ON CONFLICT DO NOTHING", c.Resource, v.Consumer)
		} else {
			c.Exec("DELETE FROM connection_refs WHERE connection_id=$1 AND consumer=$2", c.Resource, v.Consumer)
			c.Exec("UPDATE leases SET revoked_at=now() WHERE connection_id=$1 AND consumer=$2", c.Resource, v.Consumer)
		}
		return nil
	})
	for _, op := range []string{"resolve", "probe", "lease", "use", "renew", "revoke"} {
		s.internal("connections/"+op, serviceUser, "connection."+op, s.handleLease)
		if op != "resolve" && op != "probe" {
			s.internal("delegations/{id}/connections/"+op, serviceRequired, "connection."+op, s.handleLease)
		}
	}
	s.api("GET", "models", adminRequired, "model.list", func(c *C) any { return c.Rows("SELECT * FROM model_versions ORDER BY model_id,version DESC") })
	s.api("POST", "models", adminRequired, "model.version", func(c *C) any {
		var v struct {
			Model       string `json:"model_id"`
			Connection  string `json:"connection_id"`
			Name, Kind  string
			Version     int
			Context     int      `json:"max_context"`
			Output      int      `json:"max_output"`
			InputPrice  *float64 `json:"input_price"`
			OutputPrice *float64 `json:"output_price"`
			Enabled     bool
		}
		c.Bind(&v)
		Require(v.Output > 0 && v.Context >= v.Output && (v.InputPrice == nil || *v.InputPrice >= 0) && (v.OutputPrice == nil || *v.OutputPrice >= 0), "模型参数或价格无效")
		Visible(c.Exists("SELECT 1 FROM connections WHERE category='model' AND enabled AND id=$1", v.Connection))
		c.Resource = Text(v.Model, 96)
		Check(c.Exec(`INSERT INTO model_versions(model_id,version,connection_id,name,kind,max_context,max_output,input_price,output_price,enabled)
    SELECT $1,$2::int+1,$3,$4,$5,$6,$7,$8,$9,$10 WHERE $2=(SELECT coalesce(max(version),0) FROM model_versions WHERE model_id=$1)`,
			c.Resource, v.Version, v.Connection, Text(v.Name, 80), v.Kind, v.Context, v.Output, v.InputPrice, v.OutputPrice, v.Enabled) > 0, "模型版本冲突")
		return M{"model_id": v.Model, "version": v.Version + 1}
	})
}
func (s *Server) handleLease(c *C) any {
	var v struct {
		Connection      string `json:"connection_id"`
		Consumer, Lease string
	}
	c.Bind(&v)
	action := strings.TrimPrefix(c.Action, "connection.")
	jobID := c.Param("id")
	return c.TX(func() any {
		until := Now().Add(time.Minute)
		var j job
		if jobID != "" {
			j = liveJob(c, jobID, false)
			if j.Expires.Before(until) {
				until = j.Expires
			}
		}
		Permit(strings.HasPrefix(v.Consumer, c.Peer+"/") && c.Exists("SELECT 1 FROM connection_refs WHERE connection_id=$1 AND consumer=$2", v.Connection, v.Consumer))
		Permit(c.Exists(`SELECT 1 FROM connections co JOIN connection_target t ON t.id=co.target_id JOIN credentials k ON k.id=t.credential_id
   WHERE co.id=$1 AND co.enabled AND t.enabled AND k.revoked_at IS NULL AND k.expires_at>now()`, v.Connection))
		t := lookup(c, v.Connection)
		if t.Expires.Before(until) {
			until = t.Expires
		}
		perm := c.Peer + ".connection."
		if action == "resolve" || action == "probe" {
			perm += action
		} else {
			perm += "use"
		}
		requireGroupAction(c, t.Group, perm, "connection", t.ID)
		if jobID != "" {
			found := false
			for _, it := range j.Items {
				if it.ID == t.ID && it.Type == "connection" && it.Permission == perm {
					found = true
				}
			}
			Permit(found && j.Group == t.Group)
		}
		c.Resource = t.ID
		audit(c, "allowed")
		if action == "resolve" || action == "probe" {
			if action == "probe" {
				ok, _ := s.probe(c, t, false)
				t.Healthy = &ok
			}
			return M{"subject": c.Subject, "service_id": c.Service, "request_id": c.ID, "connection_id": t.ID, "name": t.Name, "provider": t.Provider, "credential_version": t.Version, "healthy": t.Healthy}
		}
		if action == "lease" {
			tok := Secret()
			c.Exec(`INSERT INTO leases(hash,connection_id,consumer,subject,cert_fingerprint,session_id,delegation_id,version,expires_at)
    VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, Hash(tok), t.ID, v.Consumer, c.Subject, c.FP, c.Session, jobID, t.Version, until)
			return M{"lease": tok, "expires_at": until}
		}
		hash := Hash(v.Lease)
		Permit(c.Exists(`SELECT 1 FROM leases WHERE hash=$1 AND connection_id=$2 AND consumer=$3 AND subject=$4 AND cert_fingerprint=$5
    AND session_id=$6 AND delegation_id=$7 AND version=$8 AND revoked_at IS NULL AND expires_at>now() FOR UPDATE`,
			hash, t.ID, v.Consumer, c.Subject, c.FP, c.Session, jobID, t.Version))
		switch action {
		case "renew":
			Must(c.Row("UPDATE leases SET expires_at=least($1,issued_at+interval '5 minutes') WHERE hash=$2 RETURNING expires_at", until, hash).Scan(&until))
			return M{"expires_at": until}
		case "revoke":
			c.Exec("UPDATE leases SET revoked_at=now() WHERE hash=$1", hash)
			return nil
		default:
			ok, n := s.probe(c, t, jobID != "")
			if !ok {
				Fail(503, "probe", "受控探测不可用")
			}
			if jobID != "" {
				return M{"database_bytes": n}
			}
			return M{"healthy": ok}
		}
	})
}
