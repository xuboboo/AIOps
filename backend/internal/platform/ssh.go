package platform

import (
	"crypto/rand"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"golang.org/x/crypto/ssh"
	"net/netip"
	"regexp"
	"slices"
	"time"
)

// attestationPolicies bind an issuing module to the only executor that may
// open a connection with the certificate it issues.
var attestationPolicies = map[string]struct{ Executor, Pool, Action string }{
	"automation": {"ops-worker", "ops", "execute"},
	"bastion":    {"session-gateway", "", "connect"},
	"delivery":   {"release-runner", "release", "release"},
}

var hostKeyRE = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)

// attestedAddress accepts the private unicast addresses sshBindingFor trusts.
func attestedAddress(s string) bool {
	ip, err := netip.ParseAddr(s)
	return err == nil && ip.Zone() == "" && ip.IsPrivate()
}

// attestExpiry bounds an attestation and never lets it outlive its CA.
func attestExpiry(days int, credential time.Time) (time.Time, string) {
	if days < 1 || days > 365 {
		return time.Time{}, "有效期须在 1 到 365 天之间"
	}
	end := Now().AddDate(0, 0, days)
	if credential.Before(end) {
		end = credential
	}
	return end, ""
}

// sshAttest is recorded by the asset service for an administrator who
// verified the host key out of band. The remote account must keep its forced
// command; that property is not observable from here.
type sshAttest struct {
	Server     string `json:"server_id"`
	Account    string `json:"account_id"`
	Group      string `json:"group_id"`
	Module     string
	Credential string `json:"credential_id"`
	Consumer   string `json:"reference_consumer"`
	Principal  string
	HostKey    string `json:"host_key"`
	Username   string
	Address    string
	Port       int
	Region     string
	Days       int
	Disable    bool
}

type sshBinding struct {
	p.SSHEndpoint
	Issuer, IssuerName, Executor, Pool, Credential, Group, HostAction, AccountAction string
	Expires                                                                          time.Time
}

func (b sshBinding) items() []p.Item {
	return []p.Item{
		{Type: "server", ID: b.Server, Permission: b.HostAction},
		{Type: "account", ID: b.Account, Permission: b.AccountAction},
	}
}
func sshBindingFor(c *C, issuer, group, server, account string) sshBinding {
	var b sshBinding
	b.Issuer, b.Group, b.Server, b.Account = issuer, group, server, account
	err := c.Row(`SELECT x.executor,x.pool,host(x.address),x.port,x.host_key,x.region,x.username,x.principal,
 x.server_action,x.account_action,x.credential_id,x.credential_version,x.generation,least(x.expires_at,k.expires_at),issuer.name
 FROM ssh_attestations x JOIN services agent ON agent.id=x.executor AND agent.enabled
 JOIN services issuer ON issuer.id=x.issuer
 JOIN credentials k ON k.id=x.credential_id AND k.version=x.credential_version AND k.kind='ssh'
 JOIN resources h ON h.id=x.server_id AND h.resource_type='server' AND h.state='active'
 JOIN resources a ON a.id=x.account_id AND a.resource_type='account' AND a.service_id=h.service_id AND a.state='active'
 JOIN credential_references cr ON cr.consumer=x.reference_consumer AND cr.credential_id=k.id AND cr.service_id=a.service_id
 WHERE x.server_id=$1 AND x.account_id=$2 AND x.issuer=$3 AND k.group_id=$4 AND h.group_id=$4 AND a.group_id=$4
 AND k.revoked_at IS NULL AND k.expires_at>now() AND x.enabled AND x.expires_at>now()`, server, account, issuer, group).
		Scan(&b.Executor, &b.Pool, &b.Address, &b.Port, &b.HostKey, &b.Region, &b.User, &b.Principal, &b.HostAction, &b.AccountAction, &b.Credential, &b.Version, &b.Generation, &b.Expires, &b.IssuerName)
	Must(err)
	ip, e := netip.ParseAddr(b.Address)
	Permit(e == nil && ip.IsPrivate() && safeName.MatchString(b.Principal) && safeName.MatchString(b.User) &&
		(b.User != "root" || b.IssuerName == "bastion") && len(b.HostKey) > 40)
	return b
}
func (s *Server) sshRoutes() {
	s.internal("ssh/endpoint", serviceUser, "ssh.resolve", func(c *C) any {
		var v p.SSHQuery
		c.Bind(&v)
		b := sshBindingFor(c, c.Service, v.Group, v.Server, v.Account)
		joint(c, b.items(), b.Group)
		return b.SSHEndpoint
	})
	// Session heartbeat: check the original issuer, scoped grant, attestation,
	// account linkage and CA version even after an SSH connection has opened.
	s.internal("ssh/revalidate", serviceRequired, "ssh.revalidate", func(c *C) any {
		var req p.SSHCertRequest
		c.Bind(&req)
		Require(IsID(req.Job) && IsID(req.Delegation) && len(req.Public) == 0 && req.Claim == nil, "需要已授权的访问会话")
		j := liveJob(c, req.Delegation, false)
		b := sshBindingFor(c, c.Service, j.Group, req.Endpoint.Server, req.Endpoint.Account)
		Permit(j.Job == req.Job && b.Pool == "" && b.SSHEndpoint == req.Endpoint &&
			c.Exists("SELECT 1 FROM services WHERE id=$1 AND purpose='session' AND enabled", b.Executor))
		for _, it := range b.items() {
			Permit(slices.Contains(j.Items, it))
		}
		return M{"valid": true}
	})
	s.internal("ssh/certificate", serviceRequired, "ssh.issue", func(c *C) any {
		var v p.SSHCertRequest
		c.Bind(&v)
		Require(IsID(v.Job) && IsID(v.Delegation) && len(v.Public) < 256, "不支持的会话公钥或任务")
		c.Resource = v.Endpoint.Account
		pub, e := ssh.ParsePublicKey(v.Public)
		Require(e == nil && pub.Type() == ssh.KeyAlgoED25519, "使用本次会话独立生成的公钥")
		return c.TX(func() any {
			j := liveJob(c, v.Delegation, true)
			b := sshBindingFor(c, j.Service, j.Group, v.Endpoint.Server, v.Endpoint.Account)
			Permit(j.Job == v.Job && c.Service == b.Executor && v.Endpoint == b.SSHEndpoint)
			for _, it := range b.items() {
				Permit(slices.Contains(j.Items, it))
			}
			if b.Pool != "" {
				Permit(v.Claim != nil && v.Claim.Job == v.Job && v.Claim.Module == j.Peer && v.Claim.Delegation == v.Delegation)
				rec := loadJob(c, v.Claim.Offer)
				Permit(rec.Assignment.Pool == b.Pool && rec.Service == c.Service && slices.Contains(rec.Assignment.Targets, b.Server))
				rec.lease(*v.Claim, c.FP)
				s.active(c, rec, *v.Claim)
			} else {
				Permit(v.Claim == nil && c.Exists("SELECT 1 FROM services WHERE id=$1 AND purpose='session'", c.Service))
			}
			var sealed []byte
			Must(c.Row("SELECT cipher FROM credentials WHERE id=$1 AND version=$2 AND revoked_at IS NULL AND expires_at>now() FOR SHARE", b.Credential, b.Version).Scan(&sealed))
			key := s.open(b.Credential, sealed)
			defer clear(key)
			signer, e := ssh.ParsePrivateKey(key)
			Check(e == nil && signer.PublicKey().Type() == ssh.KeyAlgoED25519, "签发凭据不可用")
			now := Now()
			end := now.Add(40 * time.Second)
			if j.Expires.Before(end) {
				end = j.Expires
			}
			if b.Expires.Before(end) {
				end = b.Expires
			}
			Check(end.After(now.Add(2*time.Second)), "凭据或委托即将过期")
			perms := ssh.Permissions{}
			// OpenSSH rejects a PTY request when the user certificate does not
			// carry permit-pty. Only the bastion issuer gets that extension;
			// automation and delivery keep their no-PTY certificates.
			if b.IssuerName == "bastion" {
				perms.Extensions = map[string]string{"permit-pty": ""}
			}
			cert := &ssh.Certificate{Key: pub, Serial: uint64(now.UnixNano()), CertType: ssh.UserCert, KeyId: v.Job, ValidPrincipals: []string{b.Principal}, ValidAfter: uint64(now.Unix() - 2), ValidBefore: uint64(end.Unix()), Permissions: perms}
			Must(cert.SignCert(rand.Reader, signer))
			c.Resource = b.Account
			audit(c, "allowed")
			return M{"certificate": cert.Marshal(), "expires_at": end}
		})
	})
	// Only the asset service, which owns server and account records, submits
	// attestations. Every fact below is checked again against the platform
	// registry, the service catalog and the vault rather than trusted.
	s.internal("ssh/attest", serviceUser, "ssh.attest", func(c *C) any {
		var v sshAttest
		c.Bind(&v)
		policy, known := attestationPolicies[v.Module]
		Require(c.Peer == "asset" && known && IsID(v.Server) && IsID(v.Account) && IsID(v.Group), "主机证明参数无效")
		c.Resource = v.Account
		return c.TX(func() any {
			for _, res := range [][2]string{{v.Server, "server"}, {v.Account, "account"}} {
				Permit(c.Exists("SELECT 1 FROM resources WHERE id=$1 AND module='asset' AND service_id=$2 AND resource_type=$3 AND state='active' AND group_id=$4", res[0], c.Service, res[1], v.Group))
			}
			var issuer, executor string
			Visible(c.Row("SELECT id FROM services WHERE name=$1 AND purpose='api'", v.Module).Scan(&issuer) == nil)
			// Whoever may link an account in a group may vouch for its host.
			Permit(validGroup(c, v.Group))
			requireGroupAction(c, v.Group, "asset.account.create", "group", v.Group)
			if v.Disable {
				// Withdrawal stays possible for a stopped module and an expired CA.
				Visible(c.Exec("UPDATE ssh_attestations SET enabled=false WHERE server_id=$1 AND account_id=$2 AND issuer=$3", v.Server, v.Account, issuer) > 0)
				audit(c, "allowed")
				return M{"enabled": false}
			}
			Permit(c.Exists("SELECT 1 FROM available_modules WHERE id=$1 AND enabled", v.Module))
			Permit(c.Exists("SELECT 1 FROM services WHERE id=$1 AND enabled", issuer))
			purpose := policy.Pool
			if purpose == "" {
				purpose = "session"
			}
			Visible(c.Row("SELECT id FROM services WHERE name=$1 AND enabled AND purpose=$2", policy.Executor, purpose).Scan(&executor) == nil)
			// The account reference selects the signing CA. Its current version is
			// bound, so a rotated CA has to be attested again before use.
			var credential time.Time
			Visible(c.Row("SELECT expires_at FROM credentials WHERE id=$1 AND kind='ssh' AND group_id=$2 AND revoked_at IS NULL AND expires_at>now() FOR SHARE", v.Credential, v.Group).Scan(&credential) == nil)
			Permit(c.Exists("SELECT 1 FROM credential_references WHERE credential_id=$1 AND service_id=$2 AND consumer=$3", v.Credential, c.Service, v.Consumer))
			credentialAccess(c, v.Credential, v.Group)
			Require(attestedAddress(v.Address) && v.Port >= 1 && v.Port <= 65535 && safeName.MatchString(v.Region) && safeName.MatchString(v.Username) &&
				(v.Username != "root" || v.Module == "bastion") && safeName.MatchString(v.Principal) && hostKeyRE.MatchString(v.HostKey), "主机证明无效，请核对地址、principal 与指纹")
			expires, reason := attestExpiry(v.Days, credential)
			Require(reason == "", reason)
			Check(!c.Exists(`SELECT 1 FROM ssh_attestations WHERE (credential_id=$1 OR principal=$2) AND NOT (server_id=$3 AND account_id=$4 AND issuer=$5)`,
				v.Credential, v.Principal, v.Server, v.Account, issuer), "该签名凭据或 principal 已绑定其他账号")
			var generation int
			Must(c.Row(`INSERT INTO ssh_attestations(server_id,account_id,issuer,executor,server_action,account_action,pool,address,port,region,host_key,username,principal,
   credential_id,credential_version,reference_consumer,expires_at)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,(SELECT version FROM credentials WHERE id=$14),$15,$16)
   ON CONFLICT(server_id,account_id,issuer) DO UPDATE SET executor=excluded.executor,server_action=excluded.server_action,account_action=excluded.account_action,
   pool=excluded.pool,address=excluded.address,port=excluded.port,region=excluded.region,host_key=excluded.host_key,username=excluded.username,
   principal=excluded.principal,credential_id=excluded.credential_id,credential_version=excluded.credential_version,reference_consumer=excluded.reference_consumer,
   generation=ssh_attestations.generation+1,verified_at=clock_timestamp(),expires_at=excluded.expires_at,enabled=true
   RETURNING generation`, v.Server, v.Account, issuer, executor, v.Module+".server."+policy.Action, v.Module+".account.use", policy.Pool,
				v.Address, v.Port, v.Region, v.HostKey, v.Username, v.Principal, v.Credential, v.Consumer, expires).Scan(&generation))
			audit(c, "allowed")
			return M{"enabled": true, "expires_at": expires, "generation": generation}
		})
	})
	s.internal("ssh/attestation", serviceUser, "ssh.attestation", func(c *C) any {
		var v p.SSHQuery
		c.Bind(&v)
		Require(c.Peer == "asset" && IsID(v.Server) && IsID(v.Account) && IsID(v.Group), "主机证明参数无效")
		c.Resource = v.Account
		// Reading what was vouched for needs both read grants in the owning group.
		joint(c, []p.Item{{Permission: "asset.server.read", Type: "server", ID: v.Server}, {Permission: "asset.account.read", Type: "account", ID: v.Account}}, v.Group)
		return M{"items": c.Rows(`SELECT s.name module,x.enabled,x.verified_at,least(x.expires_at,k.expires_at) expires_at,x.generation,host(x.address) address,x.port,x.region,
   x.host_key,x.username,x.principal,(k.version<>x.credential_version) credential_rotated,(NOT agent.enabled) executor_disabled,
   (x.enabled AND x.expires_at>now() AND agent.enabled AND k.revoked_at IS NULL AND k.expires_at>now() AND k.version=x.credential_version) valid
   FROM ssh_attestations x JOIN services s ON s.id=x.issuer JOIN services agent ON agent.id=x.executor JOIN credentials k ON k.id=x.credential_id
   WHERE x.server_id=$1 AND x.account_id=$2 ORDER BY s.name`, v.Server, v.Account)}
	})
}
