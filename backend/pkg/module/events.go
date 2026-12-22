package module

import (
	"context"
	"strings"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/xuboboo/AIOps/backend/pkg/infra"
	"github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func (r *Request) Storage() infra.Storage {
	var v infra.StorageConfig
	r.System("workload", M{"purpose": "storage"}, &v)
	return infra.NewStorage(v)
}
func (s *Server) RequireStorage() {
	previous := s.Ready
	s.Ready = func(ctx context.Context) (ok bool) {
		defer func() {
			if recover() != nil {
				ok = false
			}
		}()
		req := s.Background()
		req.Context = ctx
		return (previous == nil || previous(ctx)) && req.Storage().Ready(ctx)
	}
}
func (r *Request) broker() infra.Broker {
	var v infra.Broker
	r.System("workload", M{"purpose": "broker"}, &v)
	return v
}
func (r *Request) publish(ev M) {
	delete(ev, "destination")
	ev["occurred_at"] = ev["occurred_at"].(time.Time).UTC().Format(time.RFC3339Nano)
	r.broker().Send(r.Context, ev["type"].(string), ev["event_id"].(string), ev)
}
func (s *Server) Subscribe(handler func(*Request, platformv1.Event)) {
	go func() {
		for s.ctx.Err() == nil {
			Background(func() {
				s.Background().broker().Consume(s.ctx, "inbox."+s.Name, func(msg amqp.Delivery) {
					r := s.Background()
					var body platformv1.Event
					Decode(msg.Body, &body)
					source := strings.TrimSuffix(msg.Exchange, ".v1")
					Require(body.ID == msg.MessageId && body.Type == msg.RoutingKey && strings.HasPrefix(body.Type, source+".") && strings.HasSuffix(body.Type, ".v1") && IsID(body.Resource) && keyRE.MatchString(body.Request), "事件信封或来源不合法")
					_, err := time.Parse(time.RFC3339Nano, body.Occurred)
					Require(err == nil, "时间不合法")
					r.Peer = source
					r.ID = body.Request
					r.Subject = source
					r.Resource = body.Resource
					r.TX(func() any {
						digest := Digest(msg.Body)
						if r.Exec("INSERT INTO inbox(event_id,source,body_hash) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", body.ID, source, digest) == 0 {
							Check(r.Exists("SELECT 1 FROM inbox WHERE event_id=$1 AND source=$2 AND body_hash=$3", body.ID, source, digest), "消息编号冲突")
							return nil
						}
						handler(r, body)
						r.ActionOn("event", "consume", body.Resource)
						r.queueAudit("allowed")
						return nil
					})
				})
			})
			select {
			case <-s.ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
		}
	}()
}
