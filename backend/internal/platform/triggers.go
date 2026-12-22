package platform

import (
	. "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"time"
)

// Materialize a single, auditable run of a user-authorized trigger. No new
// subject, scope, certificate, version, session or validity period may be chosen.
func derive(c *C) any {
	var v Manifest
	c.Bind(&v)
	Require(IsID(v.Job) && v.TTL > 0 && v.TTL <= 3600 && !v.Triggers, "单次授权有效期最多一小时")
	return c.TX(func() any {
		c.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", c.Service+"/"+v.Job)
		j := liveJob(c, c.Resource, false)
		Permit(j.Triggers && j.Version == v.Version && slices.Equal(j.Items, sortedItems(v.Items)))
		expiry := Now().Add(time.Duration(v.TTL) * time.Second)
		if expiry.After(j.Expires) {
			expiry = j.Expires
		}
		row := c.Rows(`INSERT INTO delegations(service_id,cert_fingerprint,subject,session_id,group_id,job_id,
   template_version,items,request_id,expires_at,parent_id)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT(service_id,job_id) DO NOTHING RETURNING id`,
			j.Service, j.FP, j.Subject, j.Session, j.Group, v.Job, j.Version, j.Items, c.ID, expiry, j.ID)
		var id string
		if len(row) == 0 {
			Check(c.Row("SELECT id FROM delegations WHERE service_id=$1 AND job_id=$2 AND parent_id=$3 AND request_id=$4", j.Service, v.Job, j.ID, c.ID).Scan(&id) == nil, "任务标识已被占用")
		} else {
			id = row[0]["id"].(string)
			c.Status = 201
		}
		c.Resource = id
		out := liveJob(c, id, false).result(c)
		var receipt string
		Must(c.Row("INSERT INTO audit_subject(service_id,request_id,actor) VALUES($1,$2,$3) RETURNING receipt", c.Service, c.ID, c.Subject).Scan(&receipt))
		out["receipt"] = receipt
		audit(c, "allowed")
		return out
	})
}
