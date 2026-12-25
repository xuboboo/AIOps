package module

import (
	"context"
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

// reportDelivery hands the state of this module's queue to the platform, which
// never reads another schema. A requeue request is collected here and carried
// out locally; the events themselves never leave through any other path.
func (s *Server) reportDelivery() {
	// A platform that is down or has disabled this module rejects the report.
	// The next one retries, so only a programming error is worth a log line.
	defer func() {
		if v := recover(); v != nil {
			if _, ok := v.(Problem); !ok {
				panic(v)
			}
		}
	}()
	r := s.Background()
	var out struct {
		Requeue bool `json:"requeue"`
	}
	r.System("delivery/report", r.One(`SELECT
   (SELECT count(*) FROM outbox WHERE sent_at IS NULL AND dead_at IS NULL) pending,
   (SELECT extract(epoch FROM now()-min(occurred_at))::bigint FROM outbox WHERE sent_at IS NULL AND dead_at IS NULL) oldest_seconds,
   (SELECT count(*) FROM outbox WHERE dead_at IS NOT NULL) dead,
   (SELECT count(*) FROM notice_queue WHERE status='failed') failed_notices,
   coalesce((SELECT json_agg(json_build_object('event_id',event_id,'type',type,'actor',actor,'occurred_at',occurred_at,'attempts',attempts,'last_error',last_error))
     FROM (SELECT * FROM outbox WHERE dead_at IS NOT NULL ORDER BY occurred_at DESC LIMIT 5) recent),'[]') dead_samples`), &out)
	if out.Requeue {
		r.Exec("UPDATE outbox SET attempts=0,next_attempt=now(),dead_at=NULL WHERE dead_at IS NOT NULL")
	}
}

func (s *Server) deliveryReports(ctx context.Context) {
	for ctx.Err() == nil {
		Background(s.reportDelivery)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}
