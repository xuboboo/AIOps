package observability

import (
	"bytes"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"testing"
)

func TestProfessionalScopes(t *testing.T) {
	m := Record{ID: NewID(), Data: M{"provider": "signoz", "target_id": NewID(), "target_kind": "server"}}
	for metric, signal := range map[string]string{"aiops_cpu_percent": "metrics", "signoz_logs": "logs", "signoz_spans": "traces"} {
		query := sigQuery(m, metric, 1, 100, 15)
		for _, key := range []string{signal, m.ID, Str(m.Data, "target_id")} {
			if !bytes.Contains(query, []byte(key)) {
				t.Fatal("unscoped signal", metric)
			}
		}
	}
	s := M{"labels": []M{{"key": M{"name": "aiops_monitor_id"}, "value": m.ID}, {"key": M{"name": "aiops_target_id"}, "value": m.Data["target_id"]}}, "values": []M{{"timestamp": 20, "value": 3}, {"timestamp": 100, "value": 6}}}
	q := M{"queryName": "A", "aggregations": []M{{"series": []M{s}}}}
	b := JSON(M{"status": "success", "data": M{"data": M{"results": []M{q}}}})
	if v := sigValues(b, m, 1, 100); len(v) != 1 || v[20] != 3 {
		t.Fatal(v)
	}
	usage := JSON(M{"data": []M{{"name": "aiops-" + m.ID, "count_count": 3, "sum_totalCost": 0.5, "input": "must never return"}}})
	if u := usageValues(usage, "aiops-"+m.ID); len(u) != 2 || u["sum_totalCost"] != 0.5 {
		t.Fatal(u)
	}
	for _, f := range []func(){
		func() { sigValues(bytes.ReplaceAll(b, []byte(m.ID), []byte(NewID())), m, 1, 100) },
		func() { usageValues(usage, "aiops-"+NewID()) },
		func() { usageValues([]byte("{}"), "any") },
	} {
		func() {
			defer func() {
				if e := recover(); e == nil || ProblemFor(e).Status != 503 {
					t.Fatal("expected upstream rejection")
				}
			}()
			f()
		}()
	}
}
