package platform

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

// R06/R11/R16: a module may hold read occupancy on several scopes in parallel;
// a write scope is exclusive against every active/open occupancy on that scope.
// Lease expiry never frees a scope: it becomes unknown and needs an independent
// two-person review before another writer may acquire it.

const (
	occupancyTTLDefault = 300
	occupancyTTLMin     = 30
	occupancyTTLMax     = 3600
)

var occupancyScopeRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}:[A-Za-z0-9_./:-]{1,180}$`)

func rowStr(row M, key string) string {
	value, _ := row[key].(string)
	return value
}

func rowStrings(row M, key string) []string {
	var out []string
	if row[key] != nil {
		Decode(JSON(row[key]), &out)
	}
	return out
}

type occupancyStart struct {
	Group      string   `json:"group_id"`
	Job        string   `json:"job_id"`
	Delegation string   `json:"delegation_id"`
	Mode       string   `json:"mode"`
	Scopes     []string `json:"scopes"`
	TTL        int      `json:"ttl_seconds"`
}

type occupancyRef struct {
	ID      string `json:"occupancy_id"`
	Job     string `json:"job_id"`
	TTL     int    `json:"ttl_seconds"`
	Outcome string `json:"outcome"`
}

func normalizedScopes(items []string) []string {
	out := append([]string(nil), items...)
	slices.Sort(out)
	out = slices.Compact(out)
	return out
}

func checkOccupancyScopes(items []string, mode string) []string {
	Require(OneOf(mode, "read", "write"), "占用模式不合法")
	out := normalizedScopes(items)
	Require(len(out) > 0 && len(out) <= 64, "须提供 1 到 64 个显式资源范围")
	for _, scope := range out {
		Require(occupancyScopeRE.MatchString(scope) && !strings.Contains(scope, ".."), "资源范围不合法，不能使用通配符或相对路径")
	}
	return out
}

func checkTTL(ttl int) int {
	if ttl == 0 {
		return occupancyTTLDefault
	}
	Require(ttl >= occupancyTTLMin && ttl <= occupancyTTLMax, "占用租约须在 30 到 3600 秒之间")
	return ttl
}

func (s *Server) occupancyStatus(c *C, id string) M {
	row := c.One(`SELECT o.id,o.module,o.job_id,o.group_id,o.mode,o.state,o.generation,o.lease_until,o.unknown_at,o.unknown_reason,
 o.released_at,o.resolve_reason,o.created_at,o.updated_at,
 ARRAY(SELECT scope FROM occupancy_scope x WHERE x.occupancy_id=o.id ORDER BY scope) scopes
 FROM occupancies o WHERE o.id=$1`, id)
	return row
}

func (s *Server) acquireOccupancy(c *C) any {
	var v occupancyStart
	c.Bind(&v)
	Require(IsID(v.Group) && IsID(v.Job) && IsID(v.Delegation), "占用申请缺少有效组、任务或委托")
	scopes := checkOccupancyScopes(v.Scopes, v.Mode)
	ttl := checkTTL(v.TTL)
	c.Resource = v.Job
	return c.TX(func() any {
		Check(c.Exists(`SELECT 1 FROM delegations d JOIN services s ON s.id=d.service_id
 WHERE d.id=$1 AND s.name=$2 AND d.job_id=$3 AND d.group_id=$4 AND d.revoked_at IS NULL AND d.expires_at>now()`,
			v.Delegation, c.Peer, v.Job, v.Group), "委托不存在、已失效或与占用申请不一致")
		existing := c.Rows(`SELECT id,state,lease_until,mode,scopes FROM
 (SELECT o.id,o.state,o.lease_until,o.mode,ARRAY(SELECT scope FROM occupancy_scope x WHERE x.occupancy_id=o.id ORDER BY scope) scopes
  FROM occupancies o WHERE o.module=$1 AND o.job_id=$2 FOR UPDATE) x`, c.Peer, v.Job)
		if len(existing) > 0 {
			id := rowStr(existing[0], "id")
			Check(existing[0]["mode"] == v.Mode && slices.Equal(rowStrings(existing[0], "scopes"), scopes), "同一任务的占用范围不可变")
			switch rowStr(existing[0], "state") {
			case "released":
				Fail(409, "occupancy_finished", "该任务的资源占用已经结束，不能重新申请")
			case "unknown":
				return s.occupancyStatus(c, id)
			case "active":
				if existing[0]["lease_until"].(time.Time).Before(Now()) {
					s.markOccupancyUnknown(c, id, "lease_expired")
					return s.occupancyStatus(c, id)
				}
				c.Exec("UPDATE occupancies SET lease_until=greatest(lease_until,now()+make_interval(secs=>$2)),generation=generation+1,updated_at=now(),request_id=$3 WHERE id=$1", id, ttl, c.ID)
				audit(c, "allowed")
				return s.occupancyStatus(c, id)
			}
		}
		// Serialize acquisitions on each scope in stable order, then inspect all
		// conflicts in one statement. The partial unique index is a second guard.
		for _, scope := range scopes {
			c.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "occupancy/"+scope)
		}
		conflict := c.Rows(`SELECT os.scope,o.module,o.job_id,o.state FROM occupancy_scope os JOIN occupancies o ON o.id=os.occupancy_id
 WHERE os.scope = ANY($1::text[]) AND os.state IN ('active','unknown') AND (os.mode='write' OR $2='write')
 ORDER BY os.scope LIMIT 1`, scopes, v.Mode)
		if len(conflict) > 0 {
			reason := "写入范围"
			if conflict[0]["state"] == "unknown" {
				reason = "待核验的资源占用"
			}
			Fail(409, "occupancy_conflict", "资源范围 "+rowStr(conflict[0], "scope")+" 被"+reason+"占用")
		}
		id := NewID()
		c.Exec(`INSERT INTO occupancies(id,module,job_id,delegation_id,group_id,request_id,mode,state,lease_until)
 VALUES($1,$2,$3,$4,$5,$6,$7,'active',now()+make_interval(secs=>$8))`, id, c.Peer, v.Job, v.Delegation, v.Group, c.ID, v.Mode, ttl)
		for _, scope := range scopes {
			c.Exec("INSERT INTO occupancy_scope(occupancy_id,scope,mode,state) VALUES($1,$2,$3,'active')", id, scope, v.Mode)
		}
		c.Status = 201
		audit(c, "allowed")
		return s.occupancyStatus(c, id)
	})
}

func (s *Server) markOccupancyUnknown(c *C, id, reason string) {
	row := c.One("SELECT module,job_id,request_id FROM occupancies WHERE id=$1 FOR UPDATE", id)
	c.Exec("UPDATE occupancies SET state='unknown',unknown_at=now(),unknown_reason=$2,updated_at=now() WHERE id=$1", id, reason)
	c.Exec("UPDATE occupancy_scope SET state='unknown' WHERE occupancy_id=$1", id)
	c.Exec(`INSERT INTO platform_business_audit(request_id,module,actor,action,resource_type,resource_id,result)
 VALUES($1,'platform','scheduler','occupancy.timeout','occupancy',$2,'failed')`, rowStr(row, "request_id"), id)
}

func (s *Server) renewOccupancy(c *C) any {
	var v occupancyRef
	c.Bind(&v)
	Require(IsID(v.ID) && IsID(v.Job), "占用编号或任务编号无效")
	ttl := checkTTL(v.TTL)
	c.Resource = v.Job
	return c.TX(func() any {
		row := c.One("SELECT module,job_id,state,lease_until FROM occupancies WHERE id=$1 FOR UPDATE", v.ID)
		Visible(row["module"] == c.Peer && row["job_id"] == v.Job)
		if rowStr(row, "state") != "active" {
			return s.occupancyStatus(c, v.ID)
		}
		if row["lease_until"].(time.Time).Before(Now()) {
			s.markOccupancyUnknown(c, v.ID, "lease_expired")
			return s.occupancyStatus(c, v.ID)
		}
		c.Exec("UPDATE occupancies SET lease_until=greatest(lease_until,now()+make_interval(secs=>$2)),generation=generation+1,updated_at=now(),request_id=$3 WHERE id=$1", v.ID, ttl, c.ID)
		audit(c, "allowed")
		return s.occupancyStatus(c, v.ID)
	})
}

func (s *Server) releaseOccupancy(c *C) any {
	var v occupancyRef
	c.Bind(&v)
	Require(IsID(v.ID) && IsID(v.Job), "占用编号或任务编号无效")
	Require(OneOf(v.Outcome, "succeeded", "failed", "denied", "cancelled", "timeout", "unknown"), "占用结果不合法")
	c.Resource = v.Job
	return c.TX(func() any {
		row := c.One("SELECT module,job_id,state,request_id FROM occupancies WHERE id=$1 FOR UPDATE", v.ID)
		Visible(row["module"] == c.Peer && row["job_id"] == v.Job)
		switch rowStr(row, "state") {
		case "released":
			return s.occupancyStatus(c, v.ID)
		case "unknown":
			if v.Outcome == "unknown" {
				return s.occupancyStatus(c, v.ID)
			}
			Fail(409, "occupancy_unknown", "占用处于待核验状态，须经双人复核后解除")
		case "active":
			if v.Outcome == "unknown" {
				c.Exec("UPDATE occupancies SET state='unknown',unknown_at=now(),unknown_reason='reported_unknown',updated_at=now() WHERE id=$1", v.ID)
				c.Exec("UPDATE occupancy_scope SET state='unknown' WHERE occupancy_id=$1", v.ID)
			} else {
				c.Exec("UPDATE occupancies SET state='released',released_at=now(),resolve_reason=$2,updated_at=now() WHERE id=$1", v.ID, "outcome:"+v.Outcome)
				c.Exec("UPDATE occupancy_scope SET state='released' WHERE occupancy_id=$1", v.ID)
			}
		}
		audit(c, "allowed")
		return s.occupancyStatus(c, v.ID)
	})
}

func (s *Server) occupancySweep(ctx context.Context) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		Background(func() {
			c := &C{Context: ctx, DB: s.pool, Pool: s.pool, ID: NewID(), Kind: "occupancy", Action: "occupancy.timeout", Peer: "scheduler"}
			rows := c.Rows(`UPDATE occupancies SET state='unknown',unknown_at=now(),unknown_reason='lease_expired',updated_at=now()
 WHERE state='active' AND lease_until<now() RETURNING id,module,job_id,request_id`)
			for _, row := range rows {
				id := rowStr(row, "id")
				c.Exec("UPDATE occupancy_scope SET state='unknown' WHERE occupancy_id=$1", id)
				c.Exec(`INSERT INTO platform_business_audit(request_id,module,actor,action,resource_type,resource_id,result)
 VALUES($1,'platform','scheduler','occupancy.timeout','occupancy',$2,'failed')`, rowStr(row, "request_id"), id)
			}
		})
	}
}

func unknownCaseID(kind, rawID string) (string, string, string) {
	if kind == "occupancy" {
		return kind, rawID, rawID
	}
	if kind == "dispatch" {
		return kind, rawID, rawID
	}
	Fail(400, "invalid_case", "未知任务的类型不合法")
	return "", "", ""
}

// lockUnknownCase returns module, job ID and the external case ID while holding
// the corresponding unknown row. Dispatch case IDs are "<module>.<job_uuid>".
func lockUnknownCase(c *C, kind, id string) (string, string, string) {
	switch kind {
	case "occupancy":
		row := c.Rows("SELECT module,job_id FROM occupancies WHERE id=$1 AND state='unknown' FOR UPDATE", id)
		if len(row) == 0 {
			Fail(409, "not_unknown", "该占用不存在或已不在待核验状态")
		}
		return rowStr(row[0], "module"), rowStr(row[0], "job_id"), id
	case "dispatch":
		row := c.Rows("SELECT module,job_id FROM dispatch WHERE module||'.'||job_id=$1 AND state='unknown' FOR UPDATE", id)
		if len(row) == 0 {
			Fail(409, "not_unknown", "该任务不存在或已不在待核验状态")
		}
		return rowStr(row[0], "module"), rowStr(row[0], "job_id"), id
	default:
		Fail(400, "invalid_case", "未知任务的类型不合法")
		return "", "", ""
	}
}

func (s *Server) proposeUnknown(c *C) any {
	var in struct{ Evidence string }
	c.Bind(&in)
	evidence := Paragraph(in.Evidence, 2000)
	kind, raw := c.Param("kind"), c.Param("id")
	Require(raw != "" && len(raw) <= 160, "未知任务编号无效")
	module, job, caseID := lockUnknownCase(c, kind, raw)
	c.Resource = caseID
	pending := c.Rows("SELECT id,proposed_by,evidence FROM unknown_reviews WHERE case_kind=$1 AND case_id=$2 AND status='pending' FOR UPDATE", kind, caseID)
	if len(pending) > 0 {
		if rowStr(pending[0], "proposed_by") == c.Subject {
			return M{"id": rowStr(pending[0], "id"), "state": "pending", "case_kind": kind, "case_id": caseID, "module": module, "job_id": job}
		}
		Fail(409, "review_pending", "已有另一名管理员提交待复核提案")
	}
	id := NewID()
	c.Exec(`INSERT INTO unknown_reviews(id,case_kind,case_id,module,job_id,evidence,proposed_by) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		id, kind, caseID, module, job, evidence, c.Subject)
	return M{"id": id, "state": "pending", "case_kind": kind, "case_id": caseID, "module": module, "job_id": job}
}

func (s *Server) approveUnknown(c *C) any {
	var in struct{ Evidence, Note string }
	c.Bind(&in)
	evidence := Paragraph(in.Evidence, 2000)
	note := ""
	if strings.TrimSpace(in.Note) != "" {
		note = Paragraph(in.Note, 500)
	}
	kind, raw := c.Param("kind"), c.Param("id")
	Require(raw != "" && len(raw) <= 160, "未知任务编号无效")
	module, job, caseID := lockUnknownCase(c, kind, raw)
	c.Resource = caseID
	reviewRows := c.Rows("SELECT id,proposed_by FROM unknown_reviews WHERE case_kind=$1 AND case_id=$2 AND status='pending' FOR UPDATE", kind, caseID)
	if len(reviewRows) == 0 {
		Fail(409, "no_proposal", "没有待复核的提案")
	}
	review := rowStr(reviewRows[0], "id")
	if rowStr(reviewRows[0], "proposed_by") == c.Subject {
		Fail(403, "second_person_required", "须由提交提案以外的另一名管理员复核")
	}
	// Closing an unknown case releases its write occupancy and any dispatch
	// capacity. Both records stay in history; the release/job row itself is
	// not rewritten to succeeded and keeps its unknown result.
	c.Exec(`UPDATE dispatch SET state='verified_closed',completed_at=now(),updated_at=now(),
 failure=CASE WHEN coalesce(failure,'')='' THEN 'verified_closed' ELSE failure END
 WHERE module=$1 AND job_id=$2 AND state='unknown'`, module, job)
	c.Exec(`UPDATE occupancies SET state='released',released_at=now(),resolve_reason='verified_closed',updated_at=now()
 WHERE module=$1 AND job_id=$2 AND state IN ('active','unknown')`, module, job)
	c.Exec(`UPDATE occupancy_scope SET state='released'
 WHERE occupancy_id IN (SELECT id FROM occupancies WHERE module=$1 AND job_id=$2)`, module, job)
	c.Exec(`UPDATE unknown_reviews SET status='rejected',decided_by=$1,decision_note='superseded by '||$2,decided_at=now()
 WHERE module=$3 AND job_id=$4 AND status='pending' AND id<>$2`, c.Subject, review, module, job)
	c.Exec(`UPDATE unknown_reviews SET status='approved',decided_by=$1,decision_evidence=$2,decision_note=$3,decided_at=now()
 WHERE id=$4`, c.Subject, evidence, note, review)
	return M{"state": "released", "case_kind": kind, "case_id": caseID, "module": module, "job_id": job, "review_id": review}
}

func (s *Server) rejectUnknown(c *C) any {
	var in struct{ Note string }
	c.Bind(&in)
	note := Paragraph(in.Note, 500)
	kind, raw := c.Param("kind"), c.Param("id")
	Require(raw != "" && len(raw) <= 160, "未知任务编号无效")
	module, job, caseID := lockUnknownCase(c, kind, raw)
	c.Resource = caseID
	reviewRows := c.Rows("SELECT id,proposed_by FROM unknown_reviews WHERE case_kind=$1 AND case_id=$2 AND status='pending' FOR UPDATE", kind, caseID)
	if len(reviewRows) == 0 {
		Fail(409, "no_proposal", "没有待复核的提案")
	}
	c.Exec("UPDATE unknown_reviews SET status='rejected',decided_by=$1,decision_note=$2,decided_at=now() WHERE id=$3", c.Subject, note, rowStr(reviewRows[0], "id"))
	return M{"state": "rejected", "case_kind": kind, "case_id": caseID, "module": module, "job_id": job}
}

func (s *Server) unknownList(c *C) any {
	rows := c.Rows(`SELECT u.kind,u.case_id,u.module,u.job_id,u.group_id,u.mode,u.state,u.since,u.lease_until,u.reason,u.scopes,
 coalesce(r.id,'') review_id,coalesce(r.proposed_by,'') proposed_by,coalesce(p.display_name,'') proposed_by_name,
 coalesce(r.evidence,'') evidence,r.proposed_at
 FROM (
   SELECT 'occupancy'::text kind,o.id case_id,o.module,o.job_id,o.group_id,o.mode,o.state,o.unknown_at since,o.lease_until,
     o.unknown_reason reason,ARRAY(SELECT s.scope FROM occupancy_scope s WHERE s.occupancy_id=o.id ORDER BY s.scope) scopes
   FROM occupancies o WHERE o.state='unknown'
   UNION ALL
   SELECT 'dispatch'::text,d.module||'.'||d.job_id,d.module,d.job_id,''::text,''::text,d.state,d.updated_at,NULL::timestamptz,
     coalesce(d.failure,''),ARRAY[d.pool||':'||d.node_id]
   FROM dispatch d
   WHERE d.state='unknown' AND NOT EXISTS (SELECT 1 FROM occupancies o WHERE o.module=d.module AND o.job_id=d.job_id AND o.state='unknown')
 ) u
 LEFT JOIN LATERAL (SELECT id,proposed_by,evidence,proposed_at FROM unknown_reviews r
   WHERE r.case_kind=u.kind AND r.case_id=u.case_id AND r.status='pending' ORDER BY proposed_at DESC LIMIT 1) r ON true
 LEFT JOIN users p ON p.id=r.proposed_by
 ORDER BY u.since DESC NULLS LAST,u.case_id`)
	return c.List(rows)
}

func (s *Server) occupanciesList(c *C) any {
	state := c.Query("state")
	if state != "" && !OneOf(state, "active", "unknown", "released") {
		Fail(400, "invalid", "状态筛选不合法")
	}
	rows := c.Rows(`SELECT o.id,o.module,o.job_id,o.group_id,o.mode,o.state,o.generation,o.lease_until,o.unknown_at,o.unknown_reason,
 o.released_at,o.resolve_reason,o.created_at,o.updated_at,
 ARRAY(SELECT scope FROM occupancy_scope x WHERE x.occupancy_id=o.id ORDER BY scope) scopes
 FROM occupancies o WHERE ($1='' OR o.state=$1) ORDER BY o.created_at DESC`, state)
	return c.List(rows)
}

func (s *Server) occupancyRoutes() {
	s.internal("occupancies/acquire", serviceRequired, "occupancy.acquire", s.acquireOccupancy)
	s.internal("occupancies/renew", serviceRequired, "occupancy.renew", s.renewOccupancy)
	s.internal("occupancies/release", serviceRequired, "occupancy.release", s.releaseOccupancy)
	s.api("GET", "occupancies", adminRequired, "occupancy.list", s.occupanciesList)
	s.api("GET", "unknown", adminRequired, "unknown.list", s.unknownList)
	s.api("POST", "unknown/{kind}/{id}/propose", adminRequired, "unknown.propose", s.proposeUnknown)
	s.api("POST", "unknown/{kind}/{id}/approve", adminRequired, "unknown.approve", s.approveUnknown)
	s.api("POST", "unknown/{kind}/{id}/reject", adminRequired, "unknown.reject", s.rejectUnknown)
}
