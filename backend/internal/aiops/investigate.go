package aiops

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/xuboboo/AIOps/backend/internal/aiops/analysis"
	"github.com/xuboboo/AIOps/backend/internal/aiops/guard"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

type check struct {
	Source string `json:"source"`
	Path   string `json:"path"`
}
type investigation struct {
	r           *Request
	ctx         context.Context
	policy      Policy
	rev         int
	start, end  time.Time
	mode        string
	queries     int
	scope       Scope
	facts       []analysis.Evidence
	checks      []check
	missing     []string
	aliases     map[string]string
	recordSpans bool
}

func number(n int) string { return strconv.Itoa(n) }
func (s *investigation) addCheck(src, path string) {
	it := check{src, path}
	if !slices.Contains(s.checks, it) {
		s.checks = append(s.checks, it)
	}
}
func (s *investigation) gap(msg string) {
	if !slices.Contains(s.missing, msg) {
		s.missing = append(s.missing, msg)
	}
}
func (s *investigation) add(e analysis.Evidence) {
	if e.Available.IsZero() || e.Available.After(s.end) || !e.Occurred.Before(s.end) {
		return
	}
	for _, other := range s.facts {
		if e.Source == other.Source && e.Ref == other.Ref && e.Version == other.Version && e.Metric == other.Metric {
			return
		}
	}
	if s.aliases[e.Target] == "" {
		s.aliases[e.Target] = "R" + number(len(s.aliases)+1)
	}
	e.ID = "E" + number(len(s.facts)+1)
	e.Alias = s.aliases[e.Target]
	s.facts = append(s.facts, e)
}
func (s *investigation) read(src, path string, dest any) (ok bool) {
	if s.ctx.Err() != nil || s.queries >= s.policy.MaxQueries {
		s.gap("调查已达到时限或查询预算，部分数据未检查")
		return false
	}
	s.queries++
	ctx := s.ctx
	if s.recordSpans {
		var sp span
		ctx, sp = begin(s.ctx, "read."+src)
		defer sp.finish(s.r, s.rev)
	}
	defer func() {
		if v := recover(); v != nil {
			p := ProblemFor(v)
			if p.Status >= 500 {
				s.gap(src + " 来源暂不可用")
			} else {
				s.gap(src + " 未取得授权范围内的证据")
			}
			ok = false
		}
	}()
	req := *s.r
	req.C = s.r.Fork(ctx)
	req.Read(src, path, dest)
	return true
}
func (s *investigation) window() url.Values {
	return url.Values{"as_of": {s.end.Format(time.RFC3339Nano)}, "from": {s.start.Format(time.RFC3339Nano)}, "until": {s.end.Format(time.RFC3339Nano)}}
}

type analysisMetric struct{ Name, Unit, Kind string }
type windowResult struct {
	Samples              []analysis.Point
	Status, Metric, Unit string
	Step                 int `json:"interval_seconds"`
	Gaps                 []M
}
type inquiry struct {
	m   Record
	key string
}

func (s *investigation) metrics() {
	dict := map[string]analysisMetric{}
	if !s.read("observability", "/metrics", &dict) {
		return
	}
	queue := []inquiry{}
	later := []inquiry{}
	for _, target := range s.scope.Targets {
		var list struct {
			Items []Record
			Total int
		}
		if !s.read("observability", "/monitors?target_id="+target.ID+"&page_size=100", &list) {
			continue
		}
		if list.Total == 0 {
			s.gap("关联资源缺少当前可用的监控绑定")
			continue
		}
		if list.Total > len(list.Items) {
			s.gap("监控对象数量超过单次授权读取上限")
		}
		for _, m := range list.Items {
			if !IsID(m.ID) || m.Data["target_id"] != target.ID || m.Data["environment"] != s.scope.Environment || m.Created.After(s.end) || s.scope.Monitor != "" && s.scope.Monitor != m.ID {
				continue
			}
			if m.State != "active" {
				s.gap("有监控对象被停用或明确排除")
				continue
			}
			keys := orderedMetrics(dict, target.Kind, s.scope.Metric)
			for n, key := range keys {
				if n == 0 {
					queue = append(queue, inquiry{m, key})
				} else {
					later = append(later, inquiry{m, key})
				}
			}
		}
	}
	for _, p := range append(queue, later...) {
		var result windowResult
		q := s.window()
		q.Set("from", s.start.Add(-s.end.Sub(s.start)).Format(time.RFC3339Nano))
		q.Set("metric", p.key)
		if !s.read("observability", "/monitors/"+p.m.ID+"/window?"+q.Encode(), &result) {
			continue
		}
		if result.Status == "unavailable" || result.Status == "unconfigured" {
			s.gap("指定窗口缺少可验证的历史指标")
			continue
		}
		if result.Step <= 0 || result.Unit != dict[p.key].Unit {
			s.gap("指标单位或采样间隔不匹配")
			continue
		}
		var limit *analysis.Threshold
		if v, ok := s.policy.Thresholds[p.key]; ok {
			limit = &v
		}
		e, ok := analysis.Compare(result.Samples, s.start, s.end, s.end, result.Step, limit)
		if !ok {
			continue
		}
		if len(result.Gaps) > 0 || result.Status == "stale" {
			s.gap("部分指标断采或窗口有缺口")
		}
		e.Ref = p.m.ID
		e.Version = p.m.Revision
		e.Target = Str(p.m.Data, "target_id")
		e.Gaps = len(result.Gaps)
		e.Metric = p.key
		e.Unit = result.Unit
		s.add(e)
		s.addCheck("observability", "/monitors/"+p.m.ID)
	}
}

type episode struct {
	Event                     string `json:"event_id"`
	Incident                  string `json:"incident_id"`
	Episode                   string `json:"episode_id"`
	Target                    string `json:"target_id"`
	Metric, Unit, Environment string
	Occurred                  time.Time  `json:"occurred_at"`
	Available                 time.Time  `json:"available_at"`
	Recovered                 *time.Time `json:"recovered_at"`
	Version, Count            int
	Value                     *float64
}

func (s *investigation) alerts() {
	for _, target := range s.scope.Targets {
		q := s.window()
		q.Set("target_id", target.ID)
		q.Set("page_size", "40")
		var events struct {
			Items []episode
			Total int
		}
		if !s.read("alert", "/evidence?"+q.Encode(), &events) {
			continue
		}
		if events.Total > len(events.Items) {
			s.gap("轮次数超出预算，请缩短时间范围")
		}
		for _, ev := range events.Items {
			if !IsID(ev.Episode) || !IsID(ev.Incident) || ev.Target != target.ID || ev.Environment != s.scope.Environment {
				continue
			}
			if s.scope.Incident != "" && (s.scope.Incident != ev.Incident || s.scope.Episode != ev.Episode) {
				continue
			}
			direction := "high"
			if ev.Recovered != nil {
				direction = "recovered"
			}
			m := ev.Metric
			if !metricRE.MatchString(m) {
				m = "rule_triggered"
			}
			unit := ev.Unit
			if !OneOf(unit, "%", "秒", "ms", "B", "B/s", "个", "次") {
				unit = ""
			}
			s.add(analysis.Evidence{Source: "T05", Kind: "alert", Ref: ev.Event, Version: ev.Version, Target: target.ID, Metric: m, Incident: ev.Incident, Episode: ev.Episode, Occurred: ev.Occurred, Available: ev.Available, Value: ev.Value, Unit: unit, Recovered: ev.Recovered, Direction: direction, Count: ev.Count})
			s.addCheck("alert", "/incidents/"+ev.Incident+"?episode_id="+ev.Episode+"&as_of="+Esc(s.end.Format(time.RFC3339Nano)))
		}
	}
}
func (s *investigation) knowledge() {
	if s.scope.Business == "" {
		return
	}
	q := url.Values{"q": {s.scope.Intent}, "business_id": {s.scope.Business}, "as_of": {s.end.Format(time.RFC3339Nano)}, "page_size": {"3"}}
	var hits struct {
		Items []struct {
			Library                   string `json:"library_id"`
			Document, Digest, Excerpt string
			Available                 time.Time `json:"available_at"`
			Position, Version         int
		}
		Unavailable int
	}
	if !s.read("knowledge", "/search?"+q.Encode(), &hits) {
		return
	}
	if hits.Unavailable > 0 {
		s.gap("部分关联知识无法定位")
	}
	for _, h := range hits.Items {
		if !IsID(h.Document) || !IsID(h.Library) || len(guard.Classify(h.Excerpt)) != 0 {
			continue
		}
		s.add(analysis.Evidence{Source: "T07", Kind: "document", Ref: h.Document, Target: s.scope.Business, Version: h.Version, Occurred: h.Available, Available: h.Available, Library: h.Library, Line: h.Position, Digest: h.Digest})
		s.addCheck("knowledge", fmt.Sprintf("/libraries/%s/documents/%s/location?version=%d&line=%d&business_id=%s&as_of=%s", h.Library, h.Document, h.Version, h.Position, s.scope.Business, Esc(s.end.Format(time.RFC3339Nano))))
	}
}
func (s *investigation) collect() {
	if s.scope.Build != "" || s.scope.Job != "" {
		return
	}
	// Reserve a chance to collect each source before sorting on anomaly evidence.
	s.alerts()
	s.knowledge()
	s.metrics()
	hasMetric, hasAlarm := false, false
	for _, f := range s.facts {
		hasMetric = hasMetric || f.Source == "T02"
		hasAlarm = hasAlarm || f.Source == "T05"
	}
	if !hasMetric {
		s.gap("没有可用指标，无法确认当前负载")
	}
	if !hasAlarm {
		s.gap("本次未取得匹配的告警轮次，不能据此判定正常")
	}
	s.gap("未核实请求链路与近期变更，时间相关不能单独确定因果")
}
