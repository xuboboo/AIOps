package aiops

import (
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/xuboboo/AIOps/backend/internal/aiops/guard"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

type ItemScope struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Revision int    `json:"revision"`
	Relation string `json:"relation"`
}
type Scope struct {
	Business    string      `json:"business_id,omitempty"`
	Build       string      `json:"build_id,omitempty"`
	Job         string      `json:"job_id,omitempty"`
	Environment string      `json:"environment,omitempty"`
	Targets     []ItemScope `json:"targets"`
	Monitor     string      `json:"monitor_id,omitempty"`
	Metric      string      `json:"metric,omitempty"`
	Incident    string      `json:"incident_id,omitempty"`
	Episode     string      `json:"episode_id,omitempty"`
	Minutes     int         `json:"minutes"`
	Intent      string      `json:"intent"`
}
type Input struct {
	Question     string    `json:"question"`
	Group        string    `json:"group_id"`
	Conversation string    `json:"conversation_id"`
	Parent       string    `json:"parent_id"`
	Business     string    `json:"business_id"`
	Build        string    `json:"build_id"`
	Job          string    `json:"job_id"`
	Target       string    `json:"target_id"`
	Monitor      string    `json:"monitor_id"`
	Metric       string    `json:"metric"`
	Incident     string    `json:"incident_id"`
	Episode      string    `json:"episode_id"`
	Environment  string    `json:"environment"`
	Minutes      int       `json:"minutes"`
	Cutoff       time.Time `json:"analysis_cutoff"`
	Confirm      bool      `json:"confirmed"`
}

func matches(question string, v Record) bool {
	terms := append(Strings(v.Data, "aliases"), v.Name)
	for _, entry := range Strings(v.Data, "entries") {
		u, e := url.Parse(entry)
		if e == nil && u.Hostname() != "" {
			terms = append(terms, u.Hostname())
		}
	}
	q := strings.ToLower(question)
	for _, term := range terms {
		t := strings.ToLower(strings.TrimSpace(term))
		if len([]rune(t)) >= 2 && strings.Contains(q, t) || q == t && q != "" {
			return true
		}
	}
	return false
}
func resolve(r *Request) any {
	var in struct {
		Question string
		Group    string `json:"group_id"`
	}
	r.Bind(&in)
	groupAccess(r, in.Group, "analyze")
	guard.ValidateInput(in.Question)
	Require(len(in.Question) < 4000, "问题过长")
	out := []M{}
	for page := 1; page <= 10; page++ {
		var response struct {
			Items []Record
			Total int
		}
		q := url.Values{"group": {in.Group}, "state": {"active"}, "page": {number(page)}, "page_size": {"100"}}
		r.Read("asset", "/businesses?"+q.Encode(), &response)
		for _, v := range response.Items {
			if in.Question != "" && !matches(in.Question, v) {
				continue
			}
			out = append(out, M{"business_id": v.ID, "name": guard.SafeLabel(v.Name), "environment": guard.SafeLabel(Str(v.Data, "environment")), "entries": len(Strings(v.Data, "entries")), "revision": v.Revision})
		}
		if response.Total <= page*100 {
			break
		}
		if page == 10 {
			Fail(409, "budget", "请直接选择已授权业务")
		}
	}
	return M{"items": out, "requires_confirmation": true, "ambiguous": len(out) > 1}
}
func intent(text string) string {
	for _, term := range []string{"连接池", "超时", "卡顿", "错误率", "宕机", "内存", "网络", "CPU", "磁盘", "缓存", "连接", "响应", "数据库", "延迟"} {
		if strings.Contains(text, term) {
			return term
		}
	}
	if strings.Contains(text, "卡") || strings.Contains(text, "慢") {
		return "卡顿"
	}
	return "排查"
}
func targets(b Record, limit int) ([]ItemScope, bool) {
	rows := As[[]M](b.Data["dependencies"])
	out := []ItemScope{}
	seen := map[string]bool{"": true}
	// Expand only confirmed edges, starting at the business's own boundary.
	for depth := 0; depth < 3; depth++ {
		allowed := map[string]bool{}
		for id := range seen {
			allowed[id] = true
		}
		for _, entry := range rows {
			id := Str(entry, "id")
			if entry["status"] != "confirmed" || !allowed[Str(entry, "from")] || !IsID(id) || seen[id] {
				continue
			}
			if len(out) >= limit {
				return out, true
			}
			out = append(out, ItemScope{id, Str(entry, "kind"), int(entry["revision"].(float64)), Str(entry, "relation")})
			seen[id] = true
		}
	}
	incomplete := false
	for _, row := range rows {
		if !seen[Str(row, "id")] {
			incomplete = true
		}
	}
	return out, incomplete
}
func (run *investigation) plan(in Input) Scope {
	r := run.r
	sc := Scope{Business: in.Business, Targets: []ItemScope{}, Monitor: in.Monitor, Metric: in.Metric, Incident: in.Incident, Episode: in.Episode, Minutes: in.Minutes, Intent: intent(in.Question)}
	count := 0
	for _, id := range []string{in.Business, in.Target, in.Monitor, in.Incident, in.Build, in.Job} {
		if id != "" {
			Require(IsID(id), "无效范围标识")
			count++
		}
	}
	Require(count == 1 && in.Confirm, "请选择并确认一个业务、资源、指标、告警、构建或作业")
	if in.Build != "" || in.Job != "" {
		return run.executionScope(in, sc)
	}
	if in.Business != "" {
		run.mode = "business"
		var b Record
		path := "/businesses/" + in.Business + "?as_of=" + Esc(run.end.Format(time.RFC3339Nano))
		r.Read("asset", path, &b)
		Visible(b.Group == in.Group && b.State == "active")
		Check(in.Environment == b.Data["environment"], "请重新确认业务环境")
		sc.Environment = Str(b.Data, "environment")
		run.addCheck("asset", path)
		var limited bool
		sc.Targets, limited = targets(b, run.policy.MaxTargets)
		if limited {
			run.gap("存在未确认关系或已达目标与深度上限，请缩小调查范围")
		}
		if len(sc.Targets) == 0 {
			run.gap("缺少已确认的部署与依赖关系，请补充业务关联")
		}
	} else {
		run.mode = "resource"
		id := in.Target
		if in.Incident != "" {
			run.mode = "alert"
			Require(IsID(in.Episode), "请选择具体故障轮次")
			path := "/incidents/" + in.Incident + "?episode_id=" + in.Episode + "&as_of=" + Esc(run.end.Format(time.RFC3339Nano))
			var event M
			r.Read("alert", path, &event)
			Visible(event["group_id"] == in.Group)
			id = Str(event, "target")
			run.addCheck("alert", path)
		} else if in.Monitor != "" {
			run.mode = "metric"
			Require(metricRE.MatchString(in.Metric), "请选择支持的指标")
			path := "/monitors/" + in.Monitor
			var m Record
			r.Read("observability", path, &m)
			Visible(m.Group == in.Group)
			id = Str(m.Data, "target_id")
			run.addCheck("observability", path)
		}
		Require(IsID(id), "来源尚未映射到可调查资产")
		var v Record
		r.Read("asset", "/resources/"+id+"?as_of="+Esc(run.end.Format(time.RFC3339Nano)), &v)
		Visible(v.Group == in.Group && !v.Created.After(run.end))
		sc.Environment = Str(v.Data, "environment")
		sc.Targets = []ItemScope{{id, v.Kind, v.Revision, "直接指定"}}
	}
	Require(len(guard.Classify(sc.Environment)) == 0, "环境名称需要审核")
	for _, obj := range sc.Targets {
		run.addCheck("asset", "/resources/"+obj.ID)
	}
	return sc
}
func orderedMetrics(keys map[string]analysisMetric, kind, selected string) []string {
	out := []string{}
	order := []string{"aiops_http_latency_ms", "aiops_cpu_percent", "aiops_mysql_active_connections", "aiops_redis_latency_ms", "aiops_memory_percent"}
	for k, v := range keys {
		if metricRE.MatchString(k) && v.Kind == kind && (selected == "" || selected == k) {
			out = append(out, k)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := slices.Index(order, out[i]), slices.Index(order, out[j])
		if a < 0 {
			a = 99
		}
		if b < 0 {
			b = 99
		}
		if a != b {
			return a < b
		}
		return out[i] < out[j]
	})
	return out
}
