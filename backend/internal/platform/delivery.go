package platform

import (
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

// Each module keeps its own outbox, the platform never reads another schema,
// and a module only accepts calls from a peer it can verify. Delivery state
// therefore travels the way the events themselves do: from the module to the
// platform. A requeue is a flag the module collects with its next report.
func (s *Server) deliveryRoutes() {
	s.internal("delivery/report", serviceRequired, "delivery.report", func(c *C) any {
		var v struct {
			Pending       int64  `json:"pending"`
			OldestSeconds *int64 `json:"oldest_seconds"`
			Dead          int64  `json:"dead"`
			FailedNotices int64  `json:"failed_notices"`
			Samples       []M    `json:"dead_samples"`
		}
		c.Bind(&v)
		Require(v.Pending >= 0 && v.Dead >= 0 && v.FailedNotices >= 0 && v.Pending <= 1<<30 && v.Dead <= 1<<30 && v.FailedNotices <= 1<<30 &&
			len(v.Samples) <= 5 && len(JSON(v.Samples)) <= 16384, "投递状态无效")
		c.Exec(`INSERT INTO module_delivery(service_id,pending,oldest_seconds,dead,failed_notices,samples,reported_at)
   VALUES($1,$2,$3,$4,$5,$6,now()) ON CONFLICT(service_id) DO UPDATE SET pending=EXCLUDED.pending,oldest_seconds=EXCLUDED.oldest_seconds,
   dead=EXCLUDED.dead,failed_notices=EXCLUDED.failed_notices,samples=EXCLUDED.samples,reported_at=now()`,
			c.Service, v.Pending, v.OldestSeconds, v.Dead, v.FailedNotices, v.Samples)
		// The request is handed over once. If the module stops before acting on
		// it, its next report still shows the events and an administrator asks again.
		var requeue bool
		Must(c.Row("SELECT requeue FROM module_delivery WHERE service_id=$1 FOR UPDATE", c.Service).Scan(&requeue))
		c.Exec("UPDATE module_delivery SET requeue=false WHERE service_id=$1", c.Service)
		return M{"requeue": requeue}
	})
	s.api("GET", "delivery", adminRequired, "delivery.read", func(c *C) any {
		return M{"modules": c.Rows(`SELECT s.name id,m.manifest->>'label' label,coalesce(d.pending,0) pending,d.oldest_seconds,coalesce(d.dead,0) dead,
   coalesce(d.failed_notices,0) failed_notices,coalesce(d.samples,'[]'::jsonb) samples,d.reported_at,coalesce(d.requeue,false) requeue,
   CASE WHEN d.reported_at>now()-interval '30 seconds' THEN 'ready' ELSE 'unavailable' END state
   FROM available_modules m JOIN services s ON s.name=m.id AND s.enabled LEFT JOIN module_delivery d ON d.service_id=s.id
   WHERE m.enabled ORDER BY m.id`)}
	})
	s.api("POST", "delivery/{id}/retry", adminRequired, "delivery.retry", func(c *C) any {
		Visible(c.Exec(`UPDATE module_delivery SET requeue=true WHERE service_id=
   (SELECT s.id FROM services s JOIN available_modules m ON m.id=s.name WHERE s.name=$1 AND s.enabled AND m.enabled)`, c.Resource) > 0)
		return M{"requested": true}
	})
}
