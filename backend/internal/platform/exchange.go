package platform

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func authorizeAccess(c *C, a Access) {
	Require(IsID(a.Group) && len(a.Items) <= 500, "需要授权组和范围")
	Permit(c.Exists("SELECT 1 FROM service_groups WHERE service_id=$1 AND group_id=$2", c.Service, a.Group))
	if a.Delegation != "" {
		Permit(a.Token == nil && c.Bearer() == "" && IsID(a.Delegation))
		j := liveJob(c, a.Delegation, false)
		Permit(j.Group == a.Group && a.Job == j.Job && a.Version == j.Version && slices.Equal(sortedItems(a.Items), j.Items))
		return
	}
	if a.Token == nil {
		userAuth(c)
		joint(c, a.Items, a.Group)
		return
	}
	v := *a.Token
	validateItem(c, v)
	var id, owner, service, permission, kind, resource string
	unauthOnMissing(c.Row(`SELECT id,owner_id,coalesce(service_id,''),permission,resource_type,resource_id
  FROM tokens WHERE hash=$1 AND revoked_at IS NULL AND expires_at>now()`, Hash(c.Bearer())).Scan(&id, &owner, &service, &permission, &kind, &resource))
	c.Subject = owner
	if service != "" {
		c.Subject = service
	}
	ok := v.Permission == permission && v.Type == kind && v.ID == resource
	defer func() { c.Exec("INSERT INTO token_usage(token_id,request_id,allowed) VALUES($1,$2,$3)", id, c.ID, ok) }()
	Permit(ok)
	ok = false
	for _, it := range append([]Item{v}, a.Items...) {
		validateItem(c, it)
		if service == "" {
			Permit(c.Exists("SELECT 1 FROM effective_access WHERE user_id=$1 AND group_id=$2 AND permission=$3 AND resource_type=$4 AND resource_id=$5", owner, a.Group, it.Permission, it.Type, it.ID))
		} else {
			Permit(c.Exists("SELECT 1 FROM services WHERE id=$1 AND group_id=$2 AND enabled", service, a.Group) && tokenMatch(c, owner, service, it.Permission, it.Type, it.ID))
		}
	}
	ok = true
}
func (s *Server) exchangeRoutes() {
	s.internal("access/verify", serviceRequired, "access.verify", func(c *C) any {
		var v Access
		c.Bind(&v)
		authorizeAccess(c, v)
		audit(c, "allowed")
		return M{"subject": c.Subject, "allow": true, "group_id": v.Group}
	})
	s.internal("connections/lock", serviceUser, "connection.lock", func(c *C) any {
		var v struct {
			ID, Consumer string
			Connection   string `json:"connection_id"`
			Attached     bool
		}
		c.Bind(&v)
		c.Resource = v.ID
		Require(IsID(v.ID) && IsID(v.Connection) && safeName.MatchString(v.Consumer), "引用参数不合法")
		return c.TX(func() any {
			var g, kind string
			Must(c.Row("SELECT group_id,resource_type FROM resources WHERE service_id=$1 AND id=$2 AND state='active' FOR UPDATE", c.Service, v.ID).Scan(&g, &kind))
			if v.Attached {
				joint(c, []Item{{Permission: c.Peer + "." + kind + ".read", Type: kind, ID: v.ID}, {Permission: c.Peer + ".connection.use", Type: "connection", ID: v.Connection}}, g)
				t := lookup(c, v.Connection)
				Permit(t.Group == g)
				c.Exec("INSERT INTO connection_locks VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING", c.Service, v.ID, v.Connection, c.Peer+"/"+v.Consumer)
			} else {
				requireGroupAction(c, g, c.Peer+"."+kind+".delete", kind, v.ID)
				c.Exec("DELETE FROM connection_locks WHERE service_id=$1 AND resource_id=$2 AND connection_id=$3", c.Service, v.ID, v.Connection)
			}
			audit(c, "allowed")
			return nil
		})
	})
	s.internal("connections/exchange", serviceRequired, "connection.exchange", func(c *C) any {
		var v Exchange
		c.Bind(&v)
		c.Resource = v.Connection
		Require(IsID(v.Connection) && safeName.MatchString(v.Consumer) && safeName.MatchString(v.Operation) && len(v.Payload) <= 4<<20, "受控请求参数无效")
		v.Items = append(v.Items, Item{Permission: c.Peer + ".connection.use", Type: "connection", ID: v.Connection})
		authorizeAccess(c, v.Access)
		t := lookup(c, v.Connection)
		Permit(v.Group == t.Group && t.Healthy != nil && *t.Healthy)
		var verb, path, ct, auth, storage, token string
		Must(c.Row(`SELECT op.verb,op.path,op.content_type,op.auth,coalesce(t.backend_id,''),op.required_token
   FROM connections co JOIN connection_target t ON t.id=co.target_id JOIN connection_operations op ON op.target_id=t.id
   JOIN connection_refs x ON x.connection_id=co.id WHERE op.enabled AND op.module=$1 AND op.operation=$2
   AND co.id=$3 AND x.consumer=$4 AND t.enabled AND co.enabled`,
			c.Peer, v.Operation, v.Connection, c.Peer+"/"+v.Consumer).Scan(&verb, &path, &ct, &auth, &storage, &token))
		Permit((token == "" && v.Token == nil) || (token != "" && v.Token != nil && token == v.Token.Permission))
		Permit(!strings.Contains(path, "..") && !strings.Contains(path, "//") && strings.HasPrefix(path, "/"))
		if c.Peer == "observability" && v.Operation == "usage" {
			Permit(t.Provider == "langfuse" && verb == "GET" && OneOf(path, "/api/public/v2/metrics", "/api/public/metrics") && auth == "basic" && len(v.Payload) <= 4096)
			path += "?query=" + url.QueryEscape(string(v.Payload))
			v.Payload = nil
		}
		Require(verb == "POST" || len(v.Payload) == 0, "只读探测不接受报文")
		ctx, cancel := context.WithTimeout(c, 8*time.Second)
		defer cancel()
		roots := x509.NewCertPool()
		Permit(roots.AppendCertsFromPEM([]byte(t.CA)))
		transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: t.Host, MinVersion: tls.VersionTLS12}, DisableKeepAlives: true}
		client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		req, err := http.NewRequestWithContext(ctx, verb, "https://"+net.JoinHostPort(t.Host, strconv.Itoa(t.Port))+path, bytes.NewReader(v.Payload))
		Must(err)
		secret := s.open(t.Credential, t.Cipher)
		defer clear(secret)
		switch auth {
		case "bearer":
			req.Header.Set("Authorization", "Bearer "+string(secret))
		case "basic":
			req.SetBasicAuth(t.Login, string(secret))
		case "signoz":
			req.Header.Set("SIGNOZ-API-KEY", string(secret))
		default:
			Permit(false)
		}
		req.Header.Set("Content-Type", ct)
		if ct == "application/x-protobuf" {
			req.Header.Set("Content-Encoding", "snappy")
			req.Header.Set("X-Prometheus-Remote-Write-Version", "0.1.0")
		}
		started := time.Now()
		var first atomic.Int64
		req = req.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotFirstResponseByte: func() { first.Store(time.Since(started).Microseconds()) }}))
		resp, err := client.Do(req)
		if err != nil {
			Fail(503, "transport", "后端连接不可用")
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 || resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 {
			Fail(503, "upstream", "后端未接受受控操作")
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
		Must(err)
		if len(data) > 4<<20 {
			Fail(503, "size", "后端结果过大，请缩小时间范围")
		}
		audit(c, "allowed")
		return Response{Elapsed: float64(time.Since(started).Microseconds()) / 1000, FirstByte: float64(first.Load()) / 1000, Status: resp.StatusCode, Expires: resp.TLS.PeerCertificates[0].NotAfter.UTC().Format(time.RFC3339), Body: data, Fingerprint: Digest(resp.TLS.PeerCertificates[0].Raw), Storage: storage, Provider: t.Provider, Version: t.Version}
	})
}
