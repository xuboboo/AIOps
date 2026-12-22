package platform

import (
	"context"
	"github.com/xuboboo/AIOps/backend/pkg/infra"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"time"
)

func assignmentAllowed(c *C, a p.Assignment, downstream bool) job {
	j := liveJob(c, a.Delegation, downstream)
	Check(j.Job == a.Job && j.Version == a.Version && slices.Equal(j.Items, sortedItems(a.Items)), "任务与委托范围不一致")
	var perm string
	Permit(c.Row("SELECT target_permission FROM dispatch_routes WHERE service_id=$1 AND pool=$2 AND capability=$3", j.Service, a.Pool, a.Capability).Scan(&perm) == nil)
	var bound []string
	for _, it := range j.Items {
		if it.Permission == perm {
			bound = append(bound, it.ID)
		}
	}
	ids := slices.Clone(a.Targets)
	slices.Sort(ids)
	slices.Sort(bound)
	Permit(len(ids) > 0 && slices.Equal(ids, bound))
	return j
}
func nodeReady(c *C, a p.Assignment, node string, heartbeat int) bool {
	return c.Exists(`SELECT 1 FROM execution_nodes n JOIN services s ON n.service_id=s.id
 WHERE n.id=$1 AND n.enabled AND s.enabled AND s.purpose=n.pool AND n.pool=$2 AND n.region=$3
 AND $4=ANY(n.capabilities) AND n.tools ? $4 AND n.targets @> $5::text[]
 AND n.heartbeat>now()-make_interval(secs=>$6)
 AND EXISTS(SELECT 1 FROM service_identities i WHERE i.service_id=n.service_id AND i.revoked_at IS NULL
 AND now() BETWEEN i.not_before AND i.expires_at)`, node, a.Pool, a.Region, a.Capability, a.Targets, heartbeat)
}
func dispatchStatus(c *C, id string) M {
	return c.One(`SELECT state,node_id,pool,snapshot->>'capability' capability,snapshot->>'region' region,
 created_at,claimed_at,completed_at,updated_at,failure FROM dispatch WHERE module=$1 AND job_id=$2`, c.Peer, id)
}
func (s *Server) enqueue(c *C) any {
	var a p.Assignment
	c.Bind(&a)
	Require(IsID(a.Job) && IsID(a.Delegation) && len(a.Targets) > 0 && len(a.Targets) <= s.config.Current().MaxJobs &&
		(a.Node == "" || IsID(a.Node)) && safeName.MatchString(a.Capability) && len(a.Region) <= 128, "任务规模、能力或节点不合法")
	a.Items = sortedItems(a.Items)
	slices.Sort(a.Targets)
	c.Resource = a.Job
	return c.TX(func() any {
		c.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", c.Service+"/"+a.Job)
		if c.Exists("SELECT 1 FROM dispatch WHERE module=$1 AND job_id=$2", c.Peer, a.Job) {
			Check(c.Exists("SELECT 1 FROM dispatch WHERE module=$1 AND job_id=$2 AND snapshot=$3::jsonb", c.Peer, a.Job, a), "已有任务的执行范围不可变")
			return dispatchStatus(c, a.Job)
		}
		assignmentAllowed(c, a, false)
		var node string
		rows := c.Rows(`SELECT n.id,(SELECT count(*) FROM dispatch d WHERE d.node_id=n.id AND d.state IN ('waiting','running','cancelling','unknown')) AS load
   FROM execution_nodes n WHERE n.enabled AND n.pool=$1 AND ($2='' OR n.id=$2) ORDER BY load,n.id`, a.Pool, a.Node)
		for _, row := range rows {
			id := row["id"].(string)
			if nodeReady(c, a, id, s.config.Current().Heartbeat) {
				node = id
				break
			}
		}
		if node == "" {
			Fail(409, "no_capacity", "找不到在线且匹配区域、能力和全部目标的已启用节点")
		}
		c.Exec(`INSERT INTO dispatch(module,job_id,delegation_id,node_id,pool,snapshot,state,request_id)
   SELECT $1,$2,$3,$4,$5,$6,'waiting',request_id FROM delegations WHERE id=$3`, c.Peer, a.Job, a.Delegation, node, a.Pool, a)
		audit(c, "allowed")
		c.Status = 201
		return dispatchStatus(c, a.Job)
	})
}

type dispatchRecord struct {
	Assignment                          p.Assignment
	State, Service, LeaseHash, WorkerFP string
}

func loadJob(c *C, o p.Offer) dispatchRecord {
	c.Resource = o.Job
	var rec dispatchRecord
	Must(c.Row(`SELECT d.snapshot,d.state,n.service_id,coalesce(d.lease_hash,''),coalesce(d.worker_fp,'')
 FROM dispatch d JOIN execution_nodes n ON n.id=d.node_id
 WHERE d.module=$1 AND d.job_id=$2 AND d.delegation_id=$3 AND d.node_id=$4 AND d.request_id=$5 FOR UPDATE OF d`,
		o.Module, o.Job, o.Delegation, o.Node, o.Request).Scan(&rec.Assignment, &rec.State, &rec.Service, &rec.LeaseHash, &rec.WorkerFP))
	return rec
}
func (rec dispatchRecord) lease(proof p.Claim, fp string) {
	Permit(rec.WorkerFP == fp && proof.Lease != "" && rec.LeaseHash == Hash(proof.Lease))
}
func (s *Server) active(c *C, rec dispatchRecord, cl p.Claim) {
	Check(rec.State == "running", "任务已停止或待核验")
	Check(nodeReady(c, rec.Assignment, cl.Node, s.config.Current().Heartbeat), "执行节点已停用或不可用")
	assignmentAllowed(c, rec.Assignment, true)
}
func (s *Server) claim(c *C) any {
	var o p.Offer
	c.Bind(&o)
	return c.TX(func() any {
		rec := loadJob(c, o)
		Permit(rec.Service == c.Service)
		Check(rec.State == "waiting", "当前任务不可领取")
		cfg := s.config.Current()
		c.Exec("SELECT id FROM execution_nodes WHERE id=$1 FOR UPDATE", o.Node)
		Check(nodeReady(c, rec.Assignment, o.Node, cfg.Heartbeat), "执行节点不可用")
		Check(c.Exists(`SELECT 1 FROM execution_nodes n WHERE n.id=$1 AND n.capacity>
    (SELECT count(*) FROM dispatch WHERE node_id=n.id AND state IN ('running','cancelling','unknown'))`, o.Node), "节点已满")
		j := assignmentAllowed(c, rec.Assignment, true)
		Permit(j.Peer == o.Module)
		lease := Secret()
		c.Exec(`UPDATE dispatch SET state='running',claimed_at=now(),updated_at=now(),worker_fp=$1,lease_hash=$2 WHERE module=$3 AND job_id=$4`, c.FP, Hash(lease), o.Module, o.Job)
		audit(c, "allowed")
		return M{"lease": lease, "capability": rec.Assignment.Capability, "pool": rec.Assignment.Pool}
	})
}
func (s *Server) dispatchRoutes(ctx context.Context) {
	s.internal("nodes/options", serviceUser, "node.options", func(c *C) any {
		var v struct {
			Target p.Item
			Pool   string
			Group  string `json:"group_id"`
		}
		c.Bind(&v)
		Require(IsID(v.Target.ID) && IsID(v.Group), "须指定资源和授权组")
		joint(c, []p.Item{v.Target}, v.Group)
		return c.Rows(`SELECT n.id,n.name,n.region,n.os,n.arch,n.version,n.tools,n.capacity,
     n.enabled AND n.heartbeat>now()-make_interval(secs=>$5) AS online,
     ARRAY(SELECT d.capability FROM dispatch_routes d WHERE d.service_id=$1 AND d.pool=$2 AND d.target_permission=$3
       AND d.capability=ANY(n.capabilities) AND n.tools ? d.capability ORDER BY d.capability) AS capabilities
   FROM execution_nodes n JOIN services s ON n.service_id=s.id AND s.enabled AND s.purpose=$2
   WHERE n.pool=$2 AND $4=ANY(n.targets) AND EXISTS(SELECT 1 FROM dispatch_routes d WHERE d.service_id=$1
     AND d.pool=$2 AND d.target_permission=$3 AND d.capability=ANY(n.capabilities))
   ORDER BY n.name`, c.Service, v.Pool, v.Target.Permission, v.Target.ID, s.config.Current().Heartbeat)
	})
	s.internal("dispatch", serviceRequired, "dispatch.create", s.enqueue)
	s.internal("dispatch/{id}/status", serviceRequired, "dispatch.read", func(c *C) any { return dispatchStatus(c, c.Resource) })
	s.internal("dispatch/{id}/cancel", serviceRequired, "dispatch.cancel", func(c *C) any {
		return c.TX(func() any {
			c.Exec(`UPDATE dispatch SET state=CASE WHEN state='waiting' THEN 'cancelled' ELSE 'cancelling' END,updated_at=now(),
    completed_at=CASE WHEN state='waiting' THEN now() END WHERE module=$1 AND job_id=$2 AND state IN ('waiting','running')`, c.Peer, c.Resource)
			out := dispatchStatus(c, c.Resource)
			audit(c, "allowed")
			return out
		})
	})
	s.internal("dispatch/claim", serviceRequired, "dispatch.claim", s.claim)
	s.internal("dispatch/pulse", serviceRequired, "dispatch.pulse", func(c *C) any {
		var cl p.Claim
		c.Bind(&cl)
		return c.TX(func() any {
			rec := loadJob(c, cl.Offer)
			Permit(rec.Service == c.Service)
			rec.lease(cl, c.FP)
			if rec.State == "cancelling" {
				return M{"state": "cancelling"}
			}
			s.active(c, rec, cl)
			c.Exec("UPDATE dispatch SET updated_at=now() WHERE module=$1 AND job_id=$2", cl.Module, cl.Job)
			return M{"state": rec.State}
		})
	})
	// Module revalidates the actual channel identity (never an HTTP identity header).
	s.internal("dispatch/verify", serviceRequired, "dispatch.verify", func(c *C) any {
		var v p.LeaseProof
		c.Bind(&v)
		Permit(c.Peer == v.Module)
		return c.TX(func() any {
			rec := loadJob(c, v.Offer)
			rec.lease(v.Claim, v.Fingerprint)
			Permit(c.Exists("SELECT 1 FROM services WHERE id=$1 AND name=$2 AND enabled", rec.Service, v.Worker))
			if v.Result {
				Check(OneOf(rec.State, "running", "cancelling"), "执行租约已经结束")
			} else {
				s.active(c, rec, v.Claim)
			}
			return M{"state": rec.State, "node_id": v.Node, "capability": rec.Assignment.Capability, "pool": rec.Assignment.Pool, "region": rec.Assignment.Region}
		})
	})
	s.internal("dispatch/complete", serviceRequired, "dispatch.complete", func(c *C) any {
		var f p.Completion
		c.Bind(&f)
		Require(OneOf(f.State, "succeeded", "cancelled", "failed", "denied", "timeout", "unknown", "partial"), "无效任务状态")
		return c.TX(func() any {
			rec := loadJob(c, f.Offer)
			Permit(c.Service == rec.Service)
			rec.lease(f.Claim, c.FP)
			Check(OneOf(rec.State, "running", "cancelling"), "不能覆盖既有结果")
			c.Exec("UPDATE dispatch SET state=$1,updated_at=now(),completed_at=now() WHERE module=$2 AND job_id=$3", f.State, f.Module, f.Job)
			audit(c, "allowed")
			return nil
		})
	})
	s.api("GET", "nodes/{id}/jobs", adminRequired, "node.jobs", func(c *C) any {
		return c.Rows("SELECT module,job_id,state,pool,request_id,created_at,claimed_at,completed_at,failure FROM dispatch WHERE node_id=$1 ORDER BY created_at DESC LIMIT 100", c.Resource)
	})
	go s.schedule(ctx)
}

// Publishing is retried only while a task has never been claimed. Failed
// acknowledgments and redeliveries cannot reacquire a claimed lease.
func (s *Server) schedule(ctx context.Context) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
		Background(func() {
			if !s.config.Ready(ctx) {
				return
			}
			c := &C{Context: ctx, DB: s.pool, Pool: s.pool, ID: NewID(), Kind: "dispatch", Action: "dispatch.timeout", Peer: "scheduler"}
			c.Exec(`WITH lost AS(UPDATE dispatch SET state='unknown',failure='lost_lease',updated_at=now()
     WHERE state IN ('running','cancelling') AND updated_at<now()-interval '30 seconds' RETURNING job_id,request_id)
     INSERT INTO platform_business_audit(module,action,actor,request_id,resource_type,resource_id,result)
     SELECT 'platform','dispatch.timeout','scheduler',request_id,'dispatch',job_id,'failed' FROM lost`)
			for range min(16, s.config.Current().OutboxLimit) {
				if !s.offer(c) {
					break
				}
			}
		})
	}
}
func (s *Server) offer(c *C) bool {
	return c.TX(func() any {
		var o p.Offer
		rows := c.Rows(`SELECT module,job_id,request_id,delegation_id,node_id FROM dispatch WHERE state='waiting'
    AND next_offer<=now() ORDER BY next_offer LIMIT 1 FOR UPDATE SKIP LOCKED`)
		if len(rows) == 0 {
			return false
		}
		o = asOffer(rows[0])
		rec := loadJob(c, o)
		c.Subject = ""
		c.ID = o.Request
		if !s.eligible(c, rec, o) {
			c.Exec("UPDATE dispatch SET state='denied',failure='authorization_or_node',updated_at=now(),completed_at=now() WHERE module=$1 AND job_id=$2", o.Module, o.Job)
			c.Action = "dispatch.blocked"
			audit(c, "denied")
			return true
		}
		c.Exec("UPDATE dispatch SET next_offer=now()+interval '5 seconds',attempts=attempts+1 WHERE module=$1 AND job_id=$2", o.Module, o.Job)
		if !c.Exists(`SELECT 1 FROM execution_nodes n WHERE n.id=$1 AND n.capacity>
    (SELECT count(*) FROM dispatch WHERE node_id=n.id AND state IN ('running','cancelling','unknown'))`, o.Node) {
			return true
		}
		var enc []byte
		Must(c.Row("SELECT cipher FROM workload_secrets WHERE service='platform' AND purpose='broker'").Scan(&enc))
		var broker infra.Broker
		Decode(s.open("platform/broker", enc), &broker)
		broker.Send(c, rec.Assignment.Pool, o.Job, o)
		return true
	}).(bool)
}
func asOffer(m M) p.Offer { var o p.Offer; Decode(JSON(m), &o); return o }
func (s *Server) eligible(c *C, rec dispatchRecord, o p.Offer) (ok bool) {
	defer func() {
		if err := recover(); err != nil {
			if ProblemFor(err).Status >= 500 {
				panic(err)
			}
			ok = false
		}
	}()
	j := assignmentAllowed(c, rec.Assignment, true)
	return j.Peer == o.Module && nodeReady(c, rec.Assignment, o.Node, s.config.Current().Heartbeat)
}
