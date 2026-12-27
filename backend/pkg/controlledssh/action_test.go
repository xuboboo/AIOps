package controlledssh

import "testing"

func TestActionVocabularyIsFinite(t *testing.T) {
	for _, ok := range []Action{
		{Kind: "restart-service", Service: "nginx"},
		{Kind: "restart-service", Service: "api-worker@prod"},
		{Kind: "restart-service", Service: "db.service"},
	} {
		if !ok.Valid() {
			t.Fatalf("expected valid action %#v", ok)
		}
		cmd, good := ok.Command()
		if !good || cmd != "remediate-restart-service:"+ok.Service {
			t.Fatalf("command = %q, %v", cmd, good)
		}
	}
	bad := []Action{
		{Kind: "restart-service", Service: ""},
		{Kind: "restart-service", Service: "nginx; rm -rf /"},
		{Kind: "restart-service", Service: "nginx\ninspect-health"},
		{Kind: "restart-service", Service: "../nginx"},
		{Kind: "restart-service", Service: "-nginx"},
		{Kind: "shell", Service: "nginx"},
		{Kind: "", Service: "nginx"},
		{Kind: "restart-service", Service: string(make([]byte, 66))},
	}
	for _, a := range bad {
		if a.Valid() {
			t.Errorf("accepted dangerous/invalid action %#v", a)
			continue
		}
		if _, ok := a.Command(); ok {
			t.Errorf("invalid action produced a command: %#v", a)
		}
	}
}
