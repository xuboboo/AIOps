// publish emits control-plane fixtures only on the isolated acceptance broker.
package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"github.com/xuboboo/AIOps/backend/pkg/infra"
	"github.com/xuboboo/AIOps/backend/pkg/platformv1"
)

func main() {
	var input struct {
		Broker infra.Broker
		Events []platformv1.Event
	}
	if json.NewDecoder(os.Stdin).Decode(&input) != nil || input.Broker.Endpoint != "rabbitmq:5671" || input.Broker.User != "alert" {
		os.Exit(2)
	}
	for _, ev := range input.Events {
		if !strings.HasPrefix(ev.Type, "alert.incident.") {
			os.Exit(3)
		}
		input.Broker.Send(context.Background(), ev.Type, ev.ID, ev)
	}
}
