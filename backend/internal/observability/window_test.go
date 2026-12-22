package observability

import (
	"testing"
	"time"

	"github.com/golang/snappy"
	"github.com/prometheus/prometheus/prompb"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func TestFilter(t *testing.T) {
	m := Record{ID: NewID(), Data: M{"target_kind": "server", "target_id": NewID()}}
	now := Now()
	s := prompb.TimeSeries{Labels: []prompb.Label{
		{Name: "__name__", Value: "aiops_cpu_percent"},
		{Name: "aiops_target_id", Value: Str(m.Data, "target_id")},
		{Name: "aiops_monitor_id", Value: m.ID},
	}, Samples: []prompb.Sample{{Timestamp: now.UnixMilli(), Value: 40.2}}}
	for _, tc := range []struct {
		name      string
		label     string
		timestamp time.Time
		status    int
	}{
		{"valid", m.ID, now, 0}, {"wrong-target", NewID(), now, 403}, {"late", m.ID, now.Add(-25 * time.Hour), 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if bad := recover(); bad != nil {
					if ProblemFor(bad).Status != tc.status {
						t.Error(bad)
					}
				} else if tc.status != 0 {
					t.Error("should reject")
				}
			}()
			s.Labels[2].Value = tc.label
			s.Samples[0].Timestamp = tc.timestamp.UnixMilli()
			req := prompb.WriteRequest{Timeseries: []prompb.TimeSeries{s}}
			raw, err := req.Marshal()
			Must(err)
			_, seq := normalize(snappy.Encode(nil, raw), m, now)
			if len(seq) != 1 {
				t.Error("sample loss")
			}
		})
	}
}
func TestMixedSeries(t *testing.T) {
	defer func() {
		if failure := recover(); failure == nil || ProblemFor(failure).Status != 503 {
			t.Error("accepted mixed scope")
		}
	}()
	decode([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{},{}]}}`), Record{}, "cpu", 0, 99)
}
