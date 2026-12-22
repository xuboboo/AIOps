package platform

import (
	"cmp"
	. "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"time"
)

func sortedItems(items []Item) []Item {
	Require(len(items) > 0 && len(items) <= 1000, "委托范围须为 1 至 1000 个不同授权项")
	items = slices.Clone(items)
	slices.SortFunc(items, func(a, b Item) int {
		if d := cmp.Compare(a.Permission, b.Permission); d != 0 {
			return d
		}
		if d := cmp.Compare(a.Type, b.Type); d != 0 {
			return d
		}
		return cmp.Compare(a.ID, b.ID)
	})
	for i := 1; i < len(items); i++ {
		Require(items[i] != items[i-1], "委托包含重复授权项")
	}
	return items
}

type job struct {
	Triggers                                                     bool
	ID, Group, Service, Peer, FP, Subject, Session, Job, Version string
	Items                                                        []Item
	Expires                                                      time.Time
}

func liveJob(c *C, id string, downstream bool) job {
	var j job
	err := c.Row(`SELECT d.id,d.group_id,d.service_id,s.name,d.cert_fingerprint,d.subject,d.session_id,d.job_id,d.template_version,d.items,d.expires_at,d.allows_triggers
   FROM delegations d JOIN services s ON s.id=d.service_id AND s.enabled
   JOIN users u ON u.id=d.subject AND u.enabled JOIN sessions ss ON ss.id=d.session_id AND ss.revoked_at IS NULL
   JOIN service_identities i ON i.cert_fingerprint=d.cert_fingerprint AND i.revoked_at IS NULL
   JOIN available_modules m ON m.id=s.name AND m.enabled
   WHERE d.id=$1 AND d.expires_at>now() AND d.revoked_at IS NULL AND now() BETWEEN i.not_before AND i.expires_at
 AND (d.parent_id IS NULL OR EXISTS(SELECT 1 FROM delegations prev WHERE prev.id=d.parent_id AND prev.revoked_at IS NULL AND prev.allows_triggers AND prev.expires_at>now()))`, id).
		Scan(&j.ID, &j.Group, &j.Service, &j.Peer, &j.FP, &j.Subject, &j.Session, &j.Job, &j.Version, &j.Items, &j.Expires, &j.Triggers)
	if err != nil {
		unauthOnMissing(err)
	}
	if !downstream {
		Permit(j.Service == c.Service && j.FP == c.FP)
	}
	upstream := *c
	upstream.Subject, upstream.Service, upstream.Peer, upstream.Session = j.Subject, j.Service, j.Peer, j.Session
	checkMaintenance(&upstream)
	joint(&upstream, j.Items, j.Group)
	c.Subject, c.Session = j.Subject, j.Session
	return j
}
func (j job) result(c *C) M {
	return M{"allow": true, "subject": j.Subject, "group_id": j.Group, "service_id": j.Service, "delegation_id": j.ID, "request_id": c.ID, "expires_at": j.Expires}
}
func createDelegation(c *C) any {
	var v Manifest
	c.Bind(&v)
	if v.TTL == 0 {
		v.TTL = 3600
	}
	Require(safeName.MatchString(v.Job) && safeName.MatchString(v.Version) && v.TTL >= 1 && v.TTL <= 86400, "作业、版本或过期时间无效")
	v.Items = sortedItems(v.Items)
	return c.TX(func() any {
		c.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", c.Service+"/"+v.Job)
		var id string
		if c.Exists("SELECT 1 FROM delegations WHERE service_id=$1 AND job_id=$2", c.Service, v.Job) {
			Must(c.Row("SELECT id FROM delegations WHERE service_id=$1 AND job_id=$2 AND subject=$3", c.Service, v.Job, c.Subject).Scan(&id))
			j := liveJob(c, id, false)
			Check(j.Version == v.Version && j.Triggers == v.Triggers && slices.Equal(j.Items, v.Items), "作业范围或版本不能变更")
			return j.result(c)
		}
		d := joint(c, v.Items, "")
		id = NewID()
		c.Exec(`INSERT INTO delegations(id,service_id,cert_fingerprint,subject,session_id,group_id,job_id,template_version,items,request_id,expires_at,allows_triggers)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, id, c.Service, c.FP, c.Subject, c.Session, d.Group, v.Job, v.Version, v.Items, c.ID, Now().Add(time.Duration(v.TTL)*time.Second), v.Triggers)
		c.Resource = id
		c.Status = 201
		audit(c, "allowed")
		return liveJob(c, id, false).result(c)
	})
}
func validateDelegation(c *C) any {
	var v Grant
	c.Bind(&v)
	verify := c.Action == "delegation.verify"
	return c.TX(func() any {
		j := liveJob(c, c.Resource, verify)
		Check(j.Job == v.Job && j.Version == v.Version, "作业或版本不匹配")
		if verify {
			Permit(c.Exists(`SELECT 1 FROM resource_tickets WHERE hash=$1 AND delegation_id=$2 AND target=$3
    AND audience=$4 AND fingerprint=$5 AND expires_at>now()`, Hash(c.Bearer()), j.ID, v.Target, c.Service, c.FP))
		} else {
			Check(slices.Equal(j.Items, sortedItems(v.Items)), "委托范围不一致")
			if c.Action == "delegation.tokens" {
				Permit(slices.Contains(j.Items, v.Target))
				var id, fp string
				Must(c.Row(`SELECT s.id,i.cert_fingerprint FROM services s JOIN service_identities i ON s.id=i.service_id
     WHERE s.name=$1 AND s.enabled AND i.revoked_at IS NULL AND now() BETWEEN i.not_before AND i.expires_at`, v.Audience).Scan(&id, &fp))
				tok := Secret()
				until := Now().Add(time.Minute)
				if until.After(j.Expires) {
					until = j.Expires
				}
				c.Exec("INSERT INTO resource_tickets VALUES($1,$2,$3,$4,$5,$6)", Hash(tok), j.ID, v.Target, id, fp, until)
				audit(c, "allowed")
				return M{"token": tok, "expires_at": until}
			}
		}
		audit(c, "allowed")
		return j.result(c)
	})
}
func (s *Server) delegationRoutes() {
	s.internal("delegations/{id}/derive", serviceRequired, "delegation.derive", derive)
	s.internal("delegations", serviceUser, "delegation.create", createDelegation)
	s.internal("delegations/{id}/authorize", serviceRequired, "delegation.authorize", validateDelegation)
	s.internal("delegations/{id}/tokens", serviceRequired, "delegation.tokens", validateDelegation)
	s.internal("delegations/{id}/tokens/verify", serviceRequired, "delegation.verify", validateDelegation)
	s.internal("delegations/{id}/revoke", serviceRequired, "delegation.revoke", func(c *C) any {
		return c.TX(func() any {
			Visible(c.Exec("UPDATE delegations SET revoked_at=coalesce(revoked_at,now()) WHERE id=$1 AND service_id=$2 AND cert_fingerprint=$3", c.Resource, c.Service, c.FP) > 0)
			audit(c, "allowed")
			return nil
		})
	})
}
