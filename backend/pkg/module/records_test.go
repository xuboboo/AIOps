package module

import (
	"encoding/json"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"strings"
	"testing"
)

// The platform accepts unsigned counts only and rejects anything larger than
// 256 bytes. A diff holds the shape of a change and no business value.
func TestChanges(t *testing.T) {
	before := Record{Name: "订单库", State: "active", Group: "g", Data: M{"address": "10.0.0.1", "port": float64(5432), "tags": []any{"core", "pci"}, "owner": "ops"}}
	same := before
	same.Data = M{"tags": []any{"core", "pci"}, "owner": "ops", "port": float64(5432), "address": "10.0.0.1"}
	if diff := changes(before, same); len(diff) != 0 {
		t.Fatal("unchanged record reported a change", diff)
	}
	after := before
	after.Data = M{"address": "10.0.0.2", "port": float64(5432), "owner": "dba", "environment": "测试"}
	after.State = "maintenance"
	diff := changes(before, after)
	if diff["added"] != uint32(1) || diff["removed"] != uint32(1) || diff["updated"] != uint32(3) {
		t.Fatal(diff)
	}
	raw, _ := json.Marshal(diff)
	if len(raw) > 256 || string(raw) != `{"added":1,"removed":1,"updated":3}` {
		t.Fatal(string(raw))
	}
	var counts map[string]*uint32
	if json.Unmarshal(raw, &counts) != nil || len(counts) != 3 {
		t.Fatal("platform cannot decode the diff")
	}
	for _, value := range []string{"10.0.0.2", "dba", "maintenance", "测试", "core"} {
		if strings.Contains(string(raw), value) {
			t.Fatal("audit diff leaked a value", value)
		}
	}
	// Creation counts the stored fields; a transfer counts the new owner only.
	fresh := after
	fresh.Data = M{}
	if created := changes(fresh, after); created["added"] != uint32(4) || len(created) != 1 {
		t.Fatal(created)
	}
	moved := before
	moved.Group = "h"
	if transfer := changes(before, moved); transfer["updated"] != uint32(1) || len(transfer) != 1 {
		t.Fatal(transfer)
	}
	// A field changing type or nested content is one update, never a value leak.
	nested := M{"filter": M{"kind": "server"}}
	if diff := changes(Record{Data: M{"filter": nested}}, Record{Data: M{"filter": M{"kind": "server", "tag": "web"}}}); diff["updated"] != uint32(1) {
		t.Fatal(diff)
	}
	if diff := changes(Record{Data: M{"port": float64(22)}}, Record{Data: M{"port": "22"}}); diff["updated"] != uint32(1) {
		t.Fatal(diff)
	}
}

func TestQueueAuditDiff(t *testing.T) {
	var r Request
	r.Diff = M{"added": 2}
	if got := auditDiff(&r, "allowed"); got["added"] != 2 {
		t.Fatal(got)
	}
	// A denied or failed request rolled back, so it must not claim a change.
	if got := auditDiff(&r, "denied"); len(got) != 0 {
		t.Fatal(got)
	}
	r.Diff = nil
	if got := auditDiff(&r, "allowed"); got == nil || len(got) != 0 {
		t.Fatal(got)
	}
}
