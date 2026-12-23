package observability

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

type series struct {
	Metric map[string]string   `json:"metric"`
	Values [][]json.RawMessage `json:"values"`
}
type results struct {
	Status string
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []series
	}
}

func parseWindow(r *Request) (time.Time, time.Time, time.Time) {
	cutoff := Now()
	end := cutoff
	parse := func(key string) time.Time {
		t, err := time.Parse(time.RFC3339Nano, r.Query(key))
		Require(err == nil, "时间需使用 RFC3339 格式")
		return t.UTC()
	}
	if r.Query("as_of") != "" {
		end = parse("as_of")
		Require(!end.After(cutoff), "不能使用未来的分析时间")
		cutoff = end
	}
	if r.Query("until") != "" {
		end = parse("until")
	}
	start := end.Add(-time.Hour)
	if r.Query("from") != "" {
		start = parse("from")
	}
	Require(!end.After(cutoff) && start.Before(end) && end.Sub(start) <= 24*time.Hour, "窗口必须在截止时间之前且不超过 24 小时")
	return start, end, cutoff
}
func decode(body []byte, m Record, metric string, lo, hi int64) map[int64]float64 {
	var data results
	if json.Unmarshal(body, &data) != nil || data.Status != "success" || data.Data.ResultType != "matrix" || len(data.Data.Result) > 1 {
		Fail(503, "upstream", "指标后端返回未知或混合范围的数据")
	}
	values := map[int64]float64{}
	for _, seq := range data.Data.Result {
		if seq.Metric["aiops_monitor_id"] != m.ID || seq.Metric["aiops_target_id"] != m.Data["target_id"] || seq.Metric["__name__"] != metric {
			Fail(503, "scope", "返回序列无法确认目标")
		}
		for _, pair := range seq.Values {
			var stamp float64
			var raw string
			if len(pair) != 2 || json.Unmarshal(pair[0], &stamp) != nil || json.Unmarshal(pair[1], &raw) != nil {
				Fail(503, "sample", "指标样本格式异常")
			}
			ms := int64(math.Round(stamp * 1000))
			v, err := strconv.ParseFloat(raw, 64)
			if ms < lo || ms >= hi || err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			if _, ok := values[ms]; ok {
				Fail(503, "duplicate", "同一时间存在多份样本")
			}
			values[ms] = v
		}
	}
	return values
}
func window(r *Request) any {
	m := r.Get("monitor", r.Resource, "read")
	v := authorize(r, m, "read")
	metric := r.Query("metric")
	Require(inScope(m, metric), "指标不适用于该类目标")
	start, end, cutoff := parseWindow(r)
	step := int(m.Data["interval_seconds"].(float64))
	access := p.Access{Group: m.Group, Items: items(r, v, m, "read")}
	if metrics[metric].Kind == "gpu" {
		access.Items = append(access.Items, r.Item("server", "gpu", Str(m.Data, "target_id")))
		r.Joint(access.Items...)
	}
	result := M{"monitor_id": m.ID, "target_id": m.Data["target_id"], "instance_id": v.ID, "provider": v.Data["provider"],
		"metric": metric, "unit": metrics[metric].Unit, "from": start, "until": end, "as_of": cutoff, "interval_seconds": step, "samples": []M{}, "gaps": []M{}}
	if m.State != "active" {
		result["status"] = m.State
		return result
	}
	if prior, ok := r.At(m, cutoff); !ok || prior.State != "active" || prior.Group != m.Group || prior.Data["instance_id"] != m.Data["instance_id"] {
		result["status"] = "unconfigured"
		return result
	}
	seconds := int(end.Sub(start).Seconds()) + 1
	prom := fmt.Sprintf(`%s{aiops_monitor_id="%s",aiops_target_id="%s"}[%ds]`, metric, m.ID, Str(m.Data, "target_id"), seconds)
	form := url.Values{"query": {prom}, "time": {end.Format(time.RFC3339Nano)}}
	var values map[int64]float64
	if v.Data["provider"] == "signoz" {
		step = max(step, 60)
		result["interval_seconds"] = step
		response := alive(r, v, "range", sigQuery(m, metric, start.UnixMilli(), end.UnixMilli(), step), access)
		values = sigValues(response.Body, m, start.UnixMilli(), end.UnixMilli())
	} else {
		response := alive(r, v, "query", []byte(form.Encode()), access)
		values = decode(response.Body, m, metric, start.UnixMilli(), end.UnixMilli())
	}
	if v.Data["provider"] == "signoz" && r.Query("as_of") == "" {
		// A source sample time is not a visibility time. On native read-only
		// integrations the earliest locally verified observation is conservative.
		names := []string{}
		times := []int64{}
		hashes := []string{}
		for ts, val := range values {
			names = append(names, metric)
			times = append(times, ts)
			hashes = append(hashes, sampleDigest(val))
		}
		r.Exec(`INSERT INTO windows(monitor_id,metric,sample_ms,value_digest)
   SELECT $1,* FROM unnest($2::text[],$3::bigint[],$4::text[]) ON CONFLICT DO NOTHING`, m.ID, names, times, hashes)
		cutoff = Now()
		result["as_of"] = cutoff
	}
	records := r.Rows(`SELECT sample_ms,value_digest,available_at FROM windows WHERE monitor_id=$1 AND metric=$2
 AND sample_ms >= $3 AND sample_ms < $4 AND available_at<=$5 ORDER BY sample_ms`, m.ID, metric, start.UnixMilli(), end.UnixMilli(), cutoff)
	out := []M{}
	gaps := []M{}
	prev := start
	low, high, total := 0., 0., 0.
	missing := 0
	gap := func(to time.Time) {
		if to.Sub(prev) > time.Duration(step)*time.Second*3/2 {
			gaps = append(gaps, M{"from": prev, "until": to})
		}
	}
	for _, row := range records {
		ts := row["sample_ms"].(int64)
		v, ok := values[ts]
		if !ok || sampleDigest(v) != row["value_digest"] {
			missing++
			continue
		}
		at := time.UnixMilli(ts).UTC()
		gap(at)
		if len(out) == 0 {
			low = v
			high = v
		}
		low = min(low, v)
		high = max(high, v)
		total += v
		out = append(out, M{"at": at, "available_at": row["available_at"], "value": v})
		prev = at
	}
	gap(end)
	result["samples"] = out
	result["gaps"] = gaps
	result["unverified"] = missing
	switch {
	case len(out) == 0 && missing > 0:
		result["status"] = "unavailable"
	case len(out) == 0:
		result["status"] = "no_data"
	case end.Sub(prev) > time.Duration(2*step)*time.Second:
		result["status"] = "stale"
	case missing > 0 || len(gaps) > 0:
		result["status"] = "partial"
	default:
		result["status"] = "fresh"
	}
	if len(out) > 0 {
		result["summary"] = M{"min": low, "max": high, "mean": total / float64(len(out)), "last": out[len(out)-1]["value"], "last_at": prev, "count": len(out)}
	}
	return result
}
