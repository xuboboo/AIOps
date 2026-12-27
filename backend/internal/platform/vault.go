package platform

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"strings"
)

func (s *Server) seal(id string, secret []byte) []byte {
	block, err := aes.NewCipher(s.key)
	Must(err)
	aead, err := cipher.NewGCM(block)
	Must(err)
	nonce := make([]byte, aead.NonceSize())
	_, err = rand.Read(nonce)
	Must(err)
	return aead.Seal(nonce, nonce, secret, []byte(id))
}
func (s *Server) open(id string, sealed []byte) []byte {
	block, err := aes.NewCipher(s.key)
	Must(err)
	aead, err := cipher.NewGCM(block)
	Must(err)
	n := aead.NonceSize()
	if len(sealed) < n+aead.Overhead() {
		Fail(503, "vault", "凭据不可用")
	}
	data, err := aead.Open(nil, sealed[:n], sealed[n:], []byte(id))
	Must(err)
	return data
}
func (s *Server) credentialRoutes() {
	s.tokenRoutes()
	s.connectionRoutes()
	s.api("POST", "credentials", adminRequired, "credential.write", func(c *C) any {
		var v struct {
			Name, Group, Kind, Secret string
			Days                      int
		}
		c.Bind(&v)
		v.Name = Text(v.Name, 72)
		Require(OneOf(v.Kind, "password", "key", "certificate", "ssh", "token", "access_key") && v.Days >= 1 && v.Days <= 3650 && len(v.Secret) > 0 && len(v.Secret) <= 65536, "请检查凭据类型、内容和有效期")
		Permit(c.Exists("SELECT 1 FROM access_member a JOIN groups g ON a.group_id=g.id WHERE g.enabled AND a.group_id=$1 AND a.user_id=$2", v.Group, c.Subject))
		id := NewID()
		c.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", v.Group+v.Kind+v.Name)
		if c.Exists("SELECT 1 FROM credentials WHERE group_id=$1 AND kind=$2 AND name=$3", v.Group, v.Kind, v.Name) {
			Must(c.Row("SELECT id FROM credentials WHERE group_id=$1 AND kind=$2 AND name=$3 FOR UPDATE", v.Group, v.Kind, v.Name).Scan(&id))
		} else {
			c.Status = 201
		}
		c.Resource = id
		sealed := s.seal(id, []byte(v.Secret))
		var version int
		Must(c.Row(`INSERT INTO credentials(id,group_id,name,kind,cipher,expires_at) VALUES($1,$2,$3,$4,$5,$6)
   ON CONFLICT(id) DO UPDATE SET version=credentials.version+1,cipher=excluded.cipher,expires_at=excluded.expires_at,revoked_at=NULL,updated_at=now()
   RETURNING version`, id, v.Group, v.Name, v.Kind, sealed, Now().AddDate(0, 0, v.Days)).Scan(&version))
		return M{"id": id, "version": version}
	})
	s.api("GET", "credentials", loginRequired, "credential.list", func(c *C) any {
		return c.Rows(`SELECT id,name,group_id,kind,version,expires_at,revoked_at,updated_at,
   (SELECT count(*) FROM credential_references WHERE credential_id=k.id)+(SELECT count(*) FROM connection_target WHERE credential_id=k.id) AS refs
   FROM credentials k WHERE $1 OR EXISTS(SELECT 1 FROM access_member a JOIN groups g ON g.id=a.group_id
   WHERE a.user_id=$2 AND g.enabled AND a.group_id=k.group_id) ORDER BY updated_at DESC`, c.Admin, c.Subject)
	})
	s.api("POST", "credentials/{id}/reference", loginRequired, "credential.reference", func(c *C) any {
		credentialAccess(c, c.Resource, "")
		return M{"reference": "vault:" + c.Resource}
	})
	s.api("DELETE", "credentials/{id}", adminRequired, "credential.delete", func(c *C) any {
		Check(!c.Exists("SELECT 1 FROM credential_references WHERE credential_id=$1 UNION ALL SELECT 1 FROM connection_target WHERE credential_id=$1", c.Resource), "凭据仍有引用，请先解除")
		Visible(c.Exec("DELETE FROM credentials WHERE id=$1", c.Resource) > 0)
		return nil
	})
	s.api("POST", "credentials/{id}/revoke", adminRequired, "credential.revoke", func(c *C) any {
		Visible(c.Exec("UPDATE credentials SET revoked_at=now(),version=version+1 WHERE id=$1", c.Resource) > 0)
		return nil
	})
	s.internal("credentials/reference", serviceUser, "credential.attach", func(c *C) any {
		var v struct {
			Reference, Consumer string
			Group               string `json:"group_id"`
			Attached            bool
		}
		c.Bind(&v)
		id := strings.TrimPrefix(v.Reference, "vault:")
		Require(IsID(id) && safeName.MatchString(v.Consumer) && !strings.HasPrefix(v.Consumer, "hook-"), "凭据引用无效")
		c.Resource = id
		return c.TX(func() any {
			Permit(validGroup(c, v.Group))
			if v.Attached {
				credentialAccess(c, id, v.Group)
				c.Exec("INSERT INTO credential_references VALUES($1,$2,$3) ON CONFLICT DO NOTHING", id, c.Service, v.Consumer)
			} else {
				Permit(c.Exists("SELECT 1 FROM credentials WHERE id=$1 AND group_id=$2", id, v.Group))
				c.Exec("DELETE FROM credential_references WHERE credential_id=$1 AND service_id=$2 AND consumer=$3", id, c.Service, v.Consumer)
			}
			audit(c, "allowed")
			return M{"reference": "vault:" + id}
		})
	})
	// A service can only reveal a credential it already holds an explicit
	// reference for. The reference is attached by the module while acting for
	// an authenticated user, so losing membership or a project removes the
	// module's use path without ever exposing the vault to the browser.
	s.internal("credentials/reveal", serviceRequired, "credential.reveal", func(c *C) any {
		var v struct {
			Credential string `json:"credential_id"`
			Group      string `json:"group_id"`
			Consumer   string `json:"consumer"`
		}
		c.Bind(&v)
		Require(IsID(v.Credential) && IsID(v.Group) && safeName.MatchString(v.Consumer), "凭据引用无效")
		c.Resource = v.Credential
		var kind string
		var sealed []byte
		Must(c.Row(`SELECT k.kind,k.cipher FROM credentials k
 WHERE k.id=$1 AND k.group_id=$2 AND k.revoked_at IS NULL AND k.expires_at>now()
 AND EXISTS(SELECT 1 FROM credential_references r WHERE r.credential_id=k.id AND r.service_id=$3 AND r.consumer=$4)`,
			v.Credential, v.Group, c.Service, v.Consumer).Scan(&kind, &sealed))
		secret := s.open(v.Credential, sealed)
		defer clear(secret)
		return M{"kind": kind, "secret": string(secret)}
	})
	// Only the per-service infrastructure identity for an explicitly provisioned
	// purpose is resolved here. No user credential can be addressed by this API.
	s.internal("workload", serviceRequired, "workload.resolve", func(c *C) any {
		var v struct{ Purpose string }
		c.Bind(&v)
		Require(safeName.MatchString(v.Purpose), "用途无效")
		var enc []byte
		Must(c.Row("SELECT cipher FROM workload_secrets WHERE service=$1 AND purpose=$2", c.Peer, v.Purpose).Scan(&enc))
		var body M
		Must(json.Unmarshal(s.open(c.Peer+"/"+v.Purpose, enc), &body))
		return body
	})
}
func credentialAccess(c *C, id, group string) {
	Permit(c.Exists(`SELECT 1 FROM credentials k JOIN access_member a ON k.group_id=a.group_id
  JOIN groups g ON a.group_id=g.id WHERE k.id=$1 AND a.user_id=$2 AND k.revoked_at IS NULL
  AND k.expires_at>now() AND g.enabled AND ($3='' OR k.group_id=$3)`, id, c.Subject, group))
}
func (s *Server) tokenRoutes() {
	s.api("GET", "tokens", loginRequired, "token.list", func(c *C) any {
		return c.Rows(`SELECT id,name,service_id,permission,resource_type,resource_id,created_at,expires_at,revoked_at FROM tokens
   WHERE owner_id=$1 OR ($2 AND service_id IS NOT NULL) ORDER BY created_at DESC`, c.Subject, c.Admin)
	})
	s.api("POST", "tokens", loginRequired, "token.issue", func(c *C) any {
		var v struct {
			Name, Service, Permission, Type, ID string
			Days                                int
		}
		c.Bind(&v)
		Require(v.Days >= 1 && v.Days <= 365 && IsID(v.ID) && permissionRE.MatchString(v.Permission), "请检查作用域和有效期")
		Permit(v.Service == "" || c.Admin)
		Permit(tokenMatch(c, c.Subject, v.Service, v.Permission, v.Type, v.ID))
		c.Resource = NewID()
		tok := Secret()
		c.Exec(`INSERT INTO tokens(id,name,owner_id,service_id,hash,permission,resource_type,resource_id,expires_at)
   VALUES($1,$2,$3,NULLIF($4,''),$5,$6,$7,$8,$9)`, c.Resource, Text(v.Name, 80), c.Subject, v.Service, Hash(tok), v.Permission, v.Type, v.ID, Now().AddDate(0, 0, v.Days))
		c.Status = 201
		return M{"token": tok, "id": c.Resource}
	})
	s.api("POST", "tokens/{id}/rotate", loginRequired, "token.rotate", func(c *C) any {
		tok := Secret()
		Visible(c.Exec(`UPDATE tokens SET hash=$1 WHERE id=$2 AND (owner_id=$3 OR ($4 AND service_id IS NOT NULL))
    AND revoked_at IS NULL AND expires_at>now()`, Hash(tok), c.Resource, c.Subject, c.Admin) > 0)
		return M{"token": tok, "id": c.Resource}
	})
	s.api("DELETE", "tokens/{id}", loginRequired, "token.revoke", func(c *C) any {
		Visible(c.Exec("UPDATE tokens SET revoked_at=now() WHERE id=$1 AND (owner_id=$2 OR ($3 AND service_id IS NOT NULL))", c.Resource, c.Subject, c.Admin) > 0)
		return nil
	})
	s.api("GET", "tokens/{id}/usage", loginRequired, "token.usage", func(c *C) any {
		Visible(c.Exists("SELECT 1 FROM tokens WHERE id=$1 AND (owner_id=$2 OR ($3 AND service_id IS NOT NULL))", c.Resource, c.Subject, c.Admin))
		return c.Rows("SELECT * FROM token_usage WHERE token_id=$1 ORDER BY occurred_at DESC LIMIT 100", c.Resource)
	})
	s.api("POST", "tokens/authorize", public, "token.authorize", func(c *C) any {
		var v struct {
			Permission string
			Resource   struct{ Type, ID string }
		}
		c.Bind(&v)
		var owner, service, id, perm, typ, rid string
		unauthOnMissing(c.Row("SELECT id,owner_id,coalesce(service_id,''),permission,resource_type,resource_id FROM tokens WHERE hash=$1 AND revoked_at IS NULL AND expires_at>now()", Hash(c.Bearer())).Scan(&id, &owner, &service, &perm, &typ, &rid))
		c.Subject = owner
		if service != "" {
			c.Subject = service
		}
		allow := perm == v.Permission && typ == v.Resource.Type && rid == v.Resource.ID && tokenMatch(c, owner, service, perm, typ, rid)
		c.Exec("INSERT INTO token_usage(token_id,request_id,allowed) VALUES($1,$2,$3)", id, c.ID, allow)
		Permit(allow)
		return M{"subject": c.Subject, "allow": true, "request_id": c.ID}
	})
}
func tokenMatch(c *C, owner, service, perm, typ, id string) bool {
	if service == "" {
		return c.Exists("SELECT 1 FROM effective_access WHERE user_id=$1 AND permission=$2 AND resource_type=$3 AND resource_id=$4", owner, perm, typ, id)
	}
	return c.Exists(`SELECT 1 FROM services s JOIN groups g ON s.group_id=g.id JOIN bindings b ON b.group_id=g.id
   JOIN roles r ON r.id=b.role_id JOIN active_permission p ON p.permission=ANY(r.permissions)
   WHERE s.enabled AND g.enabled AND s.id=$1 AND p.permission=$2 AND b.resource_type=$3 AND b.resource_id=$4
   AND (($3='group' AND $4=g.id) OR EXISTS(SELECT 1 FROM resources x WHERE x.id=$4 AND x.resource_type=$3 AND x.state='active'))`, service, perm, typ, id)
}
