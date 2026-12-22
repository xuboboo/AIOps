// promwrite builds a standard Remote Write v1 frame from a single test series.
package main

import (
	"encoding/json"
	"github.com/golang/snappy"
	"github.com/prometheus/prometheus/prompb"
	"os"
)

func main() {
	var in struct {
		Monitor, Target, Metric string
		Samples                 []struct {
			At    int64
			Value float64
		}
	}
	if json.NewDecoder(os.Stdin).Decode(&in) != nil {
		os.Exit(1)
	}
	seq := prompb.TimeSeries{Labels: []prompb.Label{
		{Name: "__name__", Value: in.Metric}, {Name: "aiops_monitor_id", Value: in.Monitor}, {Name: "aiops_target_id", Value: in.Target},
	}}
	for _, s := range in.Samples {
		seq.Samples = append(seq.Samples, prompb.Sample{Timestamp: s.At, Value: s.Value})
	}
	req := prompb.WriteRequest{Timeseries: []prompb.TimeSeries{seq}}
	data, err := req.Marshal()
	if err != nil {
		os.Exit(2)
	}
	if _, err = os.Stdout.Write(snappy.Encode(nil, data)); err != nil {
		os.Exit(3)
	}
}
