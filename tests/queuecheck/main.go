// queuecheck runs only inside the disposable acceptance broker network.
package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	amqp "github.com/rabbitmq/amqp091-go"
	"os"
)

func main() {
	var inputs []struct{ User, Password string }
	if json.NewDecoder(os.Stdin).Decode(&inputs) != nil || len(inputs) != 3 {
		os.Exit(1)
	}
	ca, _ := os.ReadFile("/ca.crt")
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		os.Exit(2)
	}
	queues := []string{"task.ops", "task.build", "task.release"}
	for i, in := range inputs {
		conn, err := amqp.DialTLS("amqps://"+in.User+":"+in.Password+"@rabbitmq:5671/aiops", &tls.Config{RootCAs: roots, ServerName: "rabbitmq", MinVersion: tls.VersionTLS12})
		if err != nil {
			os.Exit(3)
		}
		for j, q := range queues {
			ch, err := conn.Channel()
			if err != nil {
				os.Exit(4)
			}
			data, ok, err := ch.Get(q, false)
			if ok {
				_ = data.Nack(false, true)
			}
			if i == j {
				if err != nil {
					os.Exit(5)
				}
			} else {
				var problem *amqp.Error
				if !errors.As(err, &problem) || problem.Code != 403 {
					os.Exit(6)
				}
			}
			_ = ch.Close()
		}
		_ = conn.Close()
	}
	fmt.Println("3 queues, 6 forbidden combinations")
}
