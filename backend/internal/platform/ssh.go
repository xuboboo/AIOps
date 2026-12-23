package platform

import (
	"crypto/rand"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"golang.org/x/crypto/ssh"
	"net/netip"
	"slices"
	"time"
)

type sshBinding struct {
	p.SSHEndpoint
	Issuer, Executor, Pool, Credential, Group, HostAction, AccountAction string
	Expires                                                              time.Time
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
 x.server_action,x.account_action,x.credential_id,x.credential_version,x.generation,least(x.expires_at,k.expires_at)
 FROM ssh_attestations x JOIN services agent ON agent.id=x.executor AND agent.enabled
 JOIN credentials k ON k.id=x.credential_id AND k.version=x.credential_version AND k.kind='ssh'
 JOIN resources h ON h.id=x.server_id AND h.resource_type='server' AND h.state='active'
 JOIN resources a ON a.id=x.account_id AND a.resource_type='account' AND a.service_id=h.service_id AND a.state='active'
 JOIN credential_references cr ON cr.consumer=x.reference_consumer AND cr.credential_id=k.id AND cr.service_id=a.service_id
 WHERE x.server_id=$1 AND x.account_id=$2 AND x.issuer=$3 AND k.group_id=$4 AND h.group_id=$4 AND a.group_id=$4
 AND k.revoked_at IS NULL AND k.expires_at>now() AND x.enabled AND x.expires_at>now()`, server, account, issuer, group).
		Scan(&b.Executor, &b.Pool, &b.Address, &b.Port, &b.HostKey, &b.Region, &b.User, &b.Principal, &b.HostAction, &b.AccountAction, &b.Credential, &b.Version, &b.Generation, &b.Expires)
	Must(err)
	ip, e := netip.ParseAddr(b.Address)
	Permit(e == nil && ip.IsPrivate() && safeName.MatchString(b.Principal) && safeName.MatchString(b.User) && b.User != "root" && len(b.HostKey) > 40)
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
			cert := &ssh.Certificate{Key: pub, Serial: uint64(now.UnixNano()), CertType: ssh.UserCert, KeyId: v.Job, ValidPrincipals: []string{b.Principal}, ValidAfter: uint64(now.Unix() - 2), ValidBefore: uint64(end.Unix())}
			Must(cert.SignCert(rand.Reader, signer))
			c.Resource = b.Account
			audit(c, "allowed")
			return M{"certificate": cert.Marshal(), "expires_at": end}
		})
	})
}
