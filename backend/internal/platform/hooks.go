package platform

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

type HookInput struct {
	Item      Item   `json:"item"`
	Reference string `json:"reference"`
	Method    string `json:"method"`
}

func (s *Server) hookRoutes() {
	s.internal("hooks/configure", serviceUser, "hook.configure", func(c *C) any {
		var v HookInput
		c.Bind(&v)
		validateItem(c, v.Item)
		c.Resource = v.Item.ID
		Require(IsID(c.Resource) && strings.HasSuffix(v.Item.Permission, ".manage"), "需指定来源管理权限")
		return c.TX(func() any {
			var g string
			Must(c.Row(`SELECT group_id FROM resources WHERE id=$1 AND service_id=$2 AND module=$3 AND state='active'
    AND resource_type=$4 FOR UPDATE`, v.Item.ID, c.Service, c.Peer, v.Item.Type).Scan(&g))
			joint(c, []Item{v.Item}, g)
			consumer := "hook-" + c.Resource
			c.Exec("DELETE FROM hook_keys WHERE service_id=$1 AND consumer=$2", c.Service, consumer)
			c.Exec("DELETE FROM credential_references WHERE service_id=$1 AND consumer=$2", c.Service, consumer)
			if v.Reference != "" {
				key, ok := strings.CutPrefix(v.Reference, "vault:")
				Require(ok && IsID(key) && OneOf(v.Method, "bearer", "hmac", "timestamp_hmac"), "接入认证配置无效")
				credentialAccess(c, key, g)
				Permit(c.Exists("SELECT 1 FROM credentials WHERE id=$1 AND kind IN ('key','token')", key))
				c.Exec("INSERT INTO credential_references(credential_id,service_id,consumer) VALUES($1,$2,$3)", key, c.Service, consumer)
				c.Exec("INSERT INTO hook_keys(credential_id,service_id,consumer,method) VALUES($1,$2,$3,$4)", key, c.Service, consumer, v.Method)
			}
			audit(c, "allowed")
			return M{"configured": v.Reference != ""}
		})
	})
	s.internal("hooks/verify", serviceRequired, "hook.verify", func(c *C) any {
		var v struct {
			ID, Signature, Timestamp string
			Payload                  []byte
		}
		c.Bind(&v)
		c.Resource = v.ID
		Require(IsID(v.ID) && len(v.Payload) <= 4<<20, "接入参数无效")
		var key, method string
		var sealed []byte
		err := c.Row(`SELECT k.id,h.method,k.cipher FROM hook_keys h
   JOIN credentials k ON k.id=h.credential_id
   JOIN groups g ON g.id=k.group_id AND g.enabled
   JOIN service_groups sg ON sg.group_id=g.id AND sg.service_id=h.service_id
   JOIN resources x ON x.id=$1 AND x.service_id=h.service_id AND x.group_id=g.id AND x.state='active'
   WHERE h.consumer='hook-'||$1 AND h.service_id=$2 AND k.revoked_at IS NULL AND k.expires_at>now()`, v.ID, c.Service).Scan(&key, &method, &sealed)
		unauthOnMissing(err)
		secret := s.open(key, sealed)
		defer clear(secret)
		ok := false
		if method == "bearer" {
			digest := sha256.Sum256(secret)
			given := sha256.Sum256([]byte(c.Bearer()))
			ok = len(secret) >= 24 && hmac.Equal(digest[:], given[:])
		} else {
			mac := hmac.New(sha256.New, secret)
			if method == "timestamp_hmac" {
				at, e := time.Parse(time.RFC3339, v.Timestamp)
				Permit(e == nil && time.Since(at) < 5*time.Minute && time.Until(at) < 5*time.Minute)
				mac.Write([]byte(v.Timestamp + "."))
			}
			mac.Write(v.Payload)
			sig, e := hex.DecodeString(strings.TrimPrefix(v.Signature, "sha256="))
			ok = e == nil && len(secret) >= 24 && hmac.Equal(sig, mac.Sum(nil))
		}
		if !ok {
			Fail(401, "hook_auth", "来源认证失败")
		}
		audit(c, "allowed")
		return M{"allow": true}
	})
}
