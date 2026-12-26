package platform

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func audience(c *C, v Audience) []M {
	validateItem(c, v.Item)
	Require(IsID(v.Group) && (v.Subject == "" || IsID(v.Subject)), "接收范围无效")
	return c.Rows(`SELECT DISTINCT u.id,u.display_name name FROM effective_access a
 JOIN service_groups sg ON sg.group_id=a.group_id AND sg.service_id=$1
 JOIN users u ON u.id=a.user_id AND u.enabled
 WHERE a.permission=$2 AND a.resource_type=$3 AND a.resource_id=$4 AND a.group_id=$5
 AND ($6='' OR a.user_id=$6) ORDER BY u.id`, c.Service, v.Item.Permission, v.Item.Type, v.Item.ID, v.Group, v.Subject)
}

var pathRE = regexp.MustCompile(`^/[a-z][a-z0-9_-]{0,36}/[a-z][a-z0-9_-]{0,40}(\?[a-z_]+=[0-9a-f-]{36})?$`)
var labelRE = regexp.MustCompile(`^[a-zA-Z0-9_\p{Han}.-]{1,48}$`)

func (s *Server) messageRoutes() {
	s.internal("audience", serviceRequired, "recipient.resolve", func(c *C) any {
		var v Audience
		c.Bind(&v)
		return audience(c, v)
	})
	s.internal("notifications/deliver", serviceRequired, "notification.deliver", func(c *C) any {
		var v Notice
		c.Bind(&v)
		Require(IsID(v.Event) && IsID(v.Subject) && !v.Occurred.IsZero() && labelRE.MatchString(v.Reference) && labelRE.MatchString(v.State) && pathRE.MatchString(v.Path) && strings.HasPrefix(v.Path, "/"+c.Peer+"/"), "通知字段无效")
		c.Resource = v.Event
		return c.TX(func() any {
			Permit(len(audience(c, v.Audience)) == 1)
			digest := Digest(JSON(v))
			n := c.Exec(`INSERT INTO messages(service_id,event_id,recipient,group_id,channel,permission,resource_type,resource_id,reference,state,path,occurred_at,digest)
    VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) ON CONFLICT DO NOTHING`, c.Service, v.Event, v.Subject, v.Group, v.Channel, v.Item.Permission, v.Item.Type, v.Item.ID, v.Reference, v.State, v.Path, v.Occurred, digest)
			if n == 0 {
				Check(c.Exists("SELECT 1 FROM messages WHERE service_id=$1 AND event_id=$2 AND recipient=$3 AND channel=$4 AND digest=$5", c.Service, v.Event, v.Subject, v.Channel, digest), "同一投递的内容发生变化")
				return M{"duplicate": true}
			}
			if v.Channel != "inbox" {
				Permit(c.Exists(`SELECT 1 FROM connections co JOIN connection_refs x ON x.connection_id=co.id
    JOIN connection_target t ON t.id=co.target_id JOIN credentials k ON k.id=t.credential_id
    WHERE co.id=$1 AND co.category='message' AND t.provider='message' AND k.group_id=$2
    AND x.consumer=$3 AND co.healthy AND co.tested_version=k.version`, v.Channel, v.Group, c.Peer+"/"+v.Group))
				t := lookup(c, v.Channel)
				body := M{"event_id": v.Event, "recipient": v.Subject, "reference": v.Reference, "state": v.State, "path": v.Path, "occurred_at": v.Occurred}
				if !s.sendMessage(c, t, body, digest) {
					Fail(503, "message", "通知渠道未确认投递")
				}
			}
			audit(c, "allowed")
			return M{"delivered": true}
		})
	})
	s.api("GET", "notifications", loginRequired, "notification.read", func(c *C) any {
		rows := c.Rows(`SELECT m.id,m.reference,m.state,m.path,m.occurred_at,m.read_at,s.name AS module
   FROM messages m JOIN services s ON s.id=m.service_id AND s.enabled
   JOIN service_groups sg ON sg.service_id=s.id AND sg.group_id=m.group_id
   JOIN effective_access a ON (a.user_id,a.group_id,a.permission,a.resource_type,a.resource_id)=
    (m.recipient,m.group_id,m.permission,m.resource_type,m.resource_id)
   WHERE m.channel='inbox' AND m.recipient=$1 AND (NOT $2 OR m.read_at IS NULL)
   ORDER BY m.occurred_at DESC,m.id`, c.Subject, c.Query("unread") == "1")
		return c.List(rows)
	})
	s.api("PUT", "notifications/{id}", loginRequired, "notification.ack", func(c *C) any {
		Visible(c.Exec("UPDATE messages SET read_at=coalesce(read_at,now()) WHERE id=$1 AND recipient=$2 AND channel='inbox'", c.Resource, c.Subject) > 0)
		return nil
	})
	s.internal("connections/options", serviceUser, "connection.options", func(c *C) any {
		var v struct {
			Consumer, Category string
			Group              string `json:"group_id"`
		}
		c.Bind(&v)
		Permit(validGroup(c, v.Group) && safeName.MatchString(v.Consumer))
		return c.Rows(`SELECT co.id,co.name,t.provider,co.tested_version=k.version AND co.healthy AS healthy
  FROM connections co JOIN connection_target t ON t.id=co.target_id JOIN credentials k ON k.id=t.credential_id
  JOIN connection_refs x ON x.connection_id=co.id JOIN effective_access a ON a.resource_id=co.id AND a.resource_type='connection'
  WHERE co.enabled AND t.enabled AND k.revoked_at IS NULL AND k.expires_at>now() AND co.category=$1
    AND k.group_id=$2 AND x.consumer=$3 AND a.user_id=$4 AND a.group_id=$2 AND a.permission=$5
  ORDER BY co.name`, v.Category, v.Group, c.Peer+"/"+v.Consumer, c.Subject, c.Peer+".connection.use")
	})
	s.internal("models/options", serviceUser, "model.options", func(c *C) any {
		var v struct {
			Consumer string
			Group    string `json:"group_id"`
		}
		c.Bind(&v)
		Permit(validGroup(c, v.Group) && safeName.MatchString(v.Consumer))
		rows := c.Rows(`WITH latest AS (SELECT DISTINCT ON (model_id) * FROM model_versions ORDER BY model_id,version DESC)
  SELECT m.model_id,m.version,m.name,m.kind,m.max_context,m.max_output,m.input_price,m.output_price,
   co.healthy AND co.tested_version=k.version AS healthy,t.host,t.port
  FROM latest m JOIN connections co ON co.id=m.connection_id JOIN connection_target t ON t.id=co.target_id
  JOIN credentials k ON k.id=t.credential_id JOIN connection_refs x ON x.connection_id=co.id
  JOIN effective_access a ON a.resource_id=co.id AND a.resource_type='connection'
  WHERE m.enabled AND co.category='model' AND co.enabled AND t.enabled AND t.provider='model'
    AND k.group_id=$1 AND k.revoked_at IS NULL AND k.expires_at>now() AND x.consumer=$2 AND a.group_id=$1
    AND a.user_id=$3 AND a.permission=$4 ORDER BY m.name`, v.Group, c.Peer+"/"+v.Consumer, c.Subject, c.Peer+".connection.use")
		// Whether a target is the deployment's own inference server decides what
		// an investigation may send it. The address itself stays here.
		for _, row := range rows {
			row["local"] = localModel(row["host"].(string), int(row["port"].(int32)))
			delete(row, "host")
			delete(row, "port")
		}
		return rows
	})
}

// Message adapters are deployment-approved HTTPS relays. Never accept a host,
// arbitrary content, contact address or secret in a module delivery request.
func (s *Server) sendMessage(ctx context.Context, t target, body M, key string) bool {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(t.CA)) {
		return false
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12, ServerName: t.Host}, DisableKeepAlives: true}
	client := http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+net.JoinHostPort(t.Host, strconv.Itoa(t.Port))+"/deliver", bytes.NewReader(JSON(body)))
	if err != nil {
		return false
	}
	secret := s.open(t.Credential, t.Cipher)
	defer clear(secret)
	req.Header.Set("Authorization", "Bearer "+string(secret))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}
