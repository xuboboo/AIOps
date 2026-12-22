package infra

import (
	"context"
	"crypto/tls"
	"net/url"
	"strings"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

type Broker struct{ Endpoint, User, Password, Vhost string }

func (b Broker) Connect() *amqp.Connection {
	u := url.URL{Scheme: "amqps", User: url.UserPassword(b.User, b.Password), Host: b.Endpoint, Path: "/" + b.Vhost}
	conn, err := amqp.DialConfig(u.String(), amqp.Config{TLSClientConfig: &tls.Config{RootCAs: Roots(), ServerName: u.Hostname(), MinVersion: tls.VersionTLS12}, Dial: amqp.DefaultDial(4 * time.Second)})
	Must(err)
	return conn
}
func (b Broker) Send(ctx context.Context, key, id string, payload any) {
	conn := b.Connect()
	defer conn.Close()
	ch, err := conn.Channel()
	Must(err)
	defer ch.Close()
	Must(ch.Confirm(false))
	undelivered := ch.NotifyReturn(make(chan amqp.Return, 1))
	sub, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	dc, err := ch.PublishWithDeferredConfirmWithContext(sub, b.User+".v1", key, true, false, amqp.Publishing{
		MessageId: id, ContentType: "application/json", DeliveryMode: amqp.Persistent, Timestamp: Now(), Body: JSON(payload),
	})
	Must(err)
	ok, err := dc.WaitContext(sub)
	Must(err)
	if !ok {
		Fail(503, "queue.nack", "消息未确认")
	}
	select {
	case <-undelivered:
		Fail(503, "queue.return", "消息没有授权接收队列")
	default:
	}
}

// Consume one bounded delivery at a time. A quorum queue enforces a delivery
// limit and routes exhausted or malformed messages to its dead-letter exchange.
func (b Broker) Consume(ctx context.Context, q string, handler func(amqp.Delivery)) {
	conn := b.Connect()
	defer conn.Close()
	ch, err := conn.Channel()
	Must(err)
	defer ch.Close()
	Must(ch.Qos(1, 0, false))
	messages, err := ch.ConsumeWithContext(ctx, q, "", false, false, false, false, nil)
	Must(err)
	for msg := range messages {
		if ctx.Err() != nil {
			return
		}
		func() {
			defer func() {
				if v := recover(); v != nil {
					p := ProblemFor(v)
					_ = msg.Nack(false, p.Status >= 500)
				}
			}()
			Require(msg.ContentType == "application/json" && len(msg.Body) <= 128<<10 && IsID(msg.MessageId) && strings.HasSuffix(msg.Exchange, ".v1"), "消息格式错误")
			handler(msg)
			Must(msg.Ack(false))
		}()
	}
}
