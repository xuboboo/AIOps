package observability

import (
	"github.com/golang/snappy"
	"github.com/prometheus/prometheus/prompb"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"math"
	"strconv"
	"strings"
	"time"
)

type Metric struct {
	Name string `json:"name"`
	Unit string `json:"unit"`
	Kind string `json:"kind"`
}

var metrics = map[string]Metric{
	"signoz_logs":                       {"日志量", "条", "signoz"},
	"signoz_spans":                      {"链路跨度数量", "个", "signoz"},
	"aiops_cpu_percent":                 {"CPU 使用率", "%", "server"},
	"aiops_memory_percent":              {"内存使用率", "%", "server"},
	"aiops_disk_percent":                {"磁盘使用率", "%", "server"},
	"aiops_io_wait_percent":             {"IO 等待", "%", "server"},
	"aiops_network_bytes_per_second":    {"网络吞吐", "B/s", "server"},
	"aiops_mysql_active_connections":    {"MySQL 活跃连接", "个", "database"},
	"aiops_mysql_slow_queries":          {"MySQL 慢查询", "次", "database"},
	"aiops_redis_latency_ms":            {"Redis 延迟", "ms", "middleware"},
	"aiops_redis_hit_percent":           {"Redis 命中率", "%", "middleware"},
	"aiops_http_latency_ms":             {"请求耗时", "ms", "application"},
	"aiops_http_error_percent":          {"请求错误率", "%", "application"},
	"aiops_gpu_percent":                 {"GPU 使用率", "%", "gpu"},
	"aiops_gpu_memory_bytes":            {"显存用量", "B", "gpu"},
	"aiops_gpu_temperature_celsius":     {"GPU 温度", "°C", "gpu"},
	"aiops_gpu_power_watts":             {"GPU 功率", "W", "gpu"},
	"aiops_llm_queue":                   {"推理排队", "个", "gpu"},
	"aiops_llm_ttft_ms":                 {"首 Token 耗时", "ms", "gpu"},
	"aiops_llm_total_tokens_per_second": {"实例总吞吐", "tokens/s", "gpu"},
}

type sample struct {
	metric string
	at     int64
	digest string
}

func sampleDigest(v float64) string { return Hash(strconv.FormatFloat(v, 'g', -1, 64)) }
func inScope(m Record, metric string) bool {
	desc, ok := metrics[metric]
	if !ok {
		return false
	}
	if desc.Kind == "signoz" {
		return m.Data["provider"] == "signoz"
	}
	if m.Data["provider"] == "langfuse" {
		return false
	}
	return desc.Kind == m.Data["target_kind"] || desc.Kind == "gpu" && m.Data["target_kind"] == "server"
}

// Validate v1 protobuf before forwarding. Regenerate the message rather than
// passing through unknown fields, exemplars or high-cardinality labels.
func normalize(raw []byte, m Record, now time.Time) ([]byte, []sample) {
	size, err := snappy.DecodedLen(raw)
	Require(err == nil && size > 0 && size <= 4<<20, "远程写入格式或解压长度不符合限制")
	bytes, err := snappy.Decode(nil, raw)
	Must(err)
	var in prompb.WriteRequest
	Require(in.Unmarshal(bytes) == nil && len(in.Timeseries) > 0 && len(in.Timeseries) <= 100, "指标批次格式不合法")
	var out prompb.WriteRequest
	samples := []sample{}
	seen := map[string]bool{}
	for _, s := range in.Timeseries {
		Require(len(s.Exemplars) == 0 && len(s.Histograms) == 0 && len(s.Samples) > 0, "只接收数值型样本")
		labels := map[string]string{}
		for _, l := range s.Labels {
			_, exists := labels[l.Name]
			Require(!exists && OneOf(l.Name, "__name__", "aiops_target_id", "aiops_monitor_id", "job", "instance"), "不接受自定义标签或重复标签")
			labels[l.Name] = l.Value
		}
		metric := labels["__name__"]
		Permit(labels["aiops_target_id"] == m.Data["target_id"] && labels["aiops_monitor_id"] == m.ID && inScope(m, metric))
		Require(!seen[metric], "同一批次请合并相同指标")
		seen[metric] = true
		series := prompb.TimeSeries{Labels: []prompb.Label{{Name: "__name__", Value: metric}, {Name: "aiops_monitor_id", Value: m.ID}, {Name: "aiops_target_id", Value: Str(m.Data, "target_id")}}}
		prev := int64(0)
		for _, n := range s.Samples {
			Require(n.Timestamp > prev && n.Timestamp <= now.Add(time.Second*15).UnixMilli() && n.Timestamp >= now.Add(-24*time.Hour).UnixMilli() && len(samples) < 4096, "样本时序、时间或数量不合法")
			Require(!math.IsNaN(n.Value) && !math.IsInf(n.Value, 0) && n.Value >= 0 && (metrics[metric].Unit != "%" || n.Value <= 100), "样本值无效")
			samples = append(samples, sample{metric, n.Timestamp, sampleDigest(n.Value)})
			series.Samples = append(series.Samples, prompb.Sample{Timestamp: n.Timestamp, Value: n.Value})
			prev = n.Timestamp
		}
		out.Timeseries = append(out.Timeseries, series)
	}
	data, err := out.Marshal()
	Must(err)
	return snappy.Encode(nil, data), samples
}
func write(r *Request) any {
	m, v, a := collector(r, "write")
	Require(strings.EqualFold(r.R.Header.Get("Content-Encoding"), "snappy") && strings.HasPrefix(r.R.Header.Get("Content-Type"), "application/x-protobuf"), "需要 Snappy 编码的 Remote Write v1")
	data, seq := normalize(r.Raw(), m, Now())
	r.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", m.ID)
	names := []string{}
	timestamps := []int64{}
	digests := []string{}
	for _, s := range seq {
		names = append(names, s.metric)
		timestamps = append(timestamps, s.at)
		digests = append(digests, s.digest)
	}
	Check(!r.Exists(`SELECT 1 FROM windows w JOIN unnest($2::text[],$3::bigint[],$4::text[]) p(metric,ms,digest)
 ON w.monitor_id=$1 AND w.metric=p.metric AND w.sample_ms=p.ms WHERE w.value_digest<>p.digest`, m.ID, names, timestamps, digests), "同一时刻已有不同的采样值")
	alive(r, v, "write", data, a)
	r.Exec(`INSERT INTO windows(monitor_id,metric,sample_ms,value_digest)
 SELECT $1,* FROM unnest($2::text[],$3::bigint[],$4::text[]) ON CONFLICT DO NOTHING`, m.ID, names, timestamps, digests)
	r.Status = 204
	return nil
}
