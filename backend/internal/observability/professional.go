package observability

import (
	"encoding/json"
	"fmt"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"math"
	"strconv"
	"time"
)

func sigQuery(m Record, metric string, start, end int64, step int) []byte {
	target := Str(m.Data, "target_id")
	Require(IsID(m.ID) && IsID(target) && inScope(m, metric), "监控标识或指标无效")
	signal := "metrics"
	agg := M{"metricName": metric, "temporality": "Unspecified", "timeAggregation": "avg", "spaceAggregation": "avg"}
	switch metric {
	case "signoz_logs":
		signal = "logs"
		agg = M{"expression": "count()"}
	case "signoz_spans":
		signal = "traces"
		agg = M{"expression": "count()"}
	}
	spec := M{"name": "A", "signal": signal, "stepInterval": max(60, step), "aggregations": []M{agg},
		"filter":  M{"expression": fmt.Sprintf("aiops_monitor_id = '%s' AND aiops_target_id = '%s'", m.ID, target)},
		"groupBy": []M{{"name": "aiops_monitor_id"}, {"name": "aiops_target_id"}}}
	return JSON(M{"start": start, "end": end, "requestType": "time_series", "compositeQuery": M{"queries": []M{{"type": "builder_query", "spec": spec}}}})
}

func sigValues(body []byte, m Record, lo, hi int64) map[int64]float64 {
	var res struct {
		Status string
		Data   struct {
			Data struct {
				Results []struct {
					QueryName    string
					Aggregations []struct {
						Series []struct {
							Labels []struct {
								Key   struct{ Name string }
								Value string
							}
							Values []struct {
								Timestamp int64
								Value     *float64
							}
						}
					}
				}
			}
		}
	}
	bad := func() { Fail(503, "upstream", "SigNoz 返回数据格式或授权范围不匹配") }
	if json.Unmarshal(body, &res) != nil || res.Status != "success" || len(res.Data.Data.Results) != 1 {
		bad()
	}
	q := res.Data.Data.Results[0]
	if q.QueryName != "A" || len(q.Aggregations) != 1 || len(q.Aggregations[0].Series) > 1 {
		bad()
	}
	out := map[int64]float64{}
	for _, series := range q.Aggregations[0].Series {
		labels := map[string]string{}
		for _, l := range series.Labels {
			labels[l.Key.Name] = l.Value
		}
		if len(series.Labels) != 2 || labels["aiops_monitor_id"] != m.ID || labels["aiops_target_id"] != m.Data["target_id"] {
			bad()
		}
		for _, p := range series.Values {
			if p.Timestamp < lo || p.Timestamp >= hi || p.Value == nil {
				continue
			}
			if _, ok := out[p.Timestamp]; ok || *p.Value < 0 {
				bad()
			}
			out[p.Timestamp] = *p.Value
		}
	}
	return out
}

func usage(r *Request) any {
	m := r.Get("monitor", r.Resource, "read")
	v := authorize(r, m, "read")
	Check(m.State == "active" && v.Data["provider"] == "langfuse", "需要有效的 Langfuse 监控绑定")
	end := Now().Truncate(time.Second)
	start := end.Add(-time.Hour)
	name := "aiops-" + m.ID
	query := M{"view": "observations", "metrics": []M{
		{"measure": "count", "aggregation": "count"}, {"measure": "inputTokens", "aggregation": "sum"}, {"measure": "outputTokens", "aggregation": "sum"}, {"measure": "totalCost", "aggregation": "sum"}},
		"dimensions": []M{{"field": "name"}}, "filters": []M{{"column": "name", "type": "string", "operator": "=", "value": name}}, "fromTimestamp": start, "toTimestamp": end}
	res := alive(r, v, "usage", JSON(query), p.Access{Group: m.Group, Items: items(r, v, m, "read")})
	return M{"name": name, "from": start, "until": end, "usage": usageValues(res.Body, name)}
}

func usageValues(body []byte, name string) M {
	var res struct{ Data []map[string]any }
	bad := func() { Fail(503, "upstream", "Langfuse 数据范围或格式异常") }
	if json.Unmarshal(body, &res) != nil || res.Data == nil || len(res.Data) > 1 {
		bad()
	}
	out := M{}
	for _, row := range res.Data {
		if row["name"] != name {
			bad()
		}
		for _, key := range []string{"count_count", "sum_inputTokens", "sum_outputTokens", "sum_totalCost"} {
			if row[key] == nil && key != "count_count" {
				continue
			}
			n, ok := row[key].(float64)
			if raw, isText := row[key].(string); isText {
				var err error
				n, err = strconv.ParseFloat(raw, 64)
				ok = err == nil
			}
			if !ok || math.IsInf(n, 0) || math.IsNaN(n) || n < 0 {
				bad()
			}
			out[key] = n
		}
	}
	return out
}
