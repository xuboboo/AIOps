package alert

import (
	"regexp"
	"slices"
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

var keyPattern = regexp.MustCompile(`^[a-zA-Z0-9_./:-]{1,96}$`)
var severity = []string{"critical", "error", "warning", "info"}

func saveSource(r *Request) any {
	var v struct {
		Name, Provider, Environment, Instance, Owner string
		Group                                        string `json:"group_id"`
	}
	r.Bind(&v)
	Require(OneOf(v.Provider, "signoz", "webhook", "delivery", "automation"), "未支持此来源")
	if v.Provider == "signoz" {
		Require(IsID(v.Instance), "需登记可观测实例")
	}
	data := M{"provider": v.Provider, "environment": Text(v.Environment, 48), "owner": v.Owner, "instance": v.Instance, "mapping_version": 1}
	return r.Create("source", v.Name, v.Group, r.Key(v.Group, v.Name), "test", data)
}
func sources(r *Request) any {
	seq := r.ListRecords("source")
	for i, v := range seq {
		stats := r.One(`SELECT max(received_at) last_received,count(*) FILTER(WHERE reason!='') pending,
   count(*) FILTER(WHERE stage='test') samples FROM receipts WHERE source_id=$1`, v.ID)
		v.Data["stats"] = stats
		v.Data["endpoint"] = "/hooks/alert/ingest?source=" + v.ID
		seq[i] = v
	}
	return r.Paginate(seq)
}
func sourceState(r *Request) any {
	var in struct {
		State, Reference, Method string
		Revision                 int
	}
	r.Bind(&in)
	v := r.Get("source", r.Resource, "manage")
	r.Joint(r.Item("source", "read", v.ID), r.Item("source", "manage", v.ID))
	internal := OneOf(Str(v.Data, "provider"), "delivery", "automation")
	Check(in.Revision == v.Revision, "来源已变化")
	if in.Method != "" {
		Check(v.State != "active" && !internal, "请先停用外部来源")
		r.ConfigureHook("source", v.ID, in.Reference, in.Method)
		v.Data["auth"] = in.Method
		v.Data["configured"] = in.Reference != ""
		in.State = "test"
	}
	Require(OneOf(in.State, "test", "active", "disabled"), "未知状态")
	if in.State == "active" {
		if !internal {
			Check(v.Data["configured"] == true, "尚未接入来源凭据")
			Check(r.Exists("SELECT 1 FROM records WHERE kind='rule' AND data->>'source_id'=$1 AND state='active'", v.ID), "需要先配置规则")
			Check(!r.Exists(`SELECT 1 FROM records a WHERE kind='rule' AND data->>'source_id'=$1 AND state='active' AND NOT EXISTS(
    SELECT 1 FROM verified_sources s WHERE s.source_id=$1 AND s.rule_id=a.id AND s.source_version=$2 AND s.rule_version=a.revision AND s.ended_at IS NOT NULL)`, v.ID, v.Revision), "每条启用规则均需用当前版本完成触发和恢复演练")
			if v.Data["provider"] == "signoz" {
				var backend Record
				r.Read("observability", "/instances/"+Str(v.Data, "instance"), &backend)
				Check(backend.State == "active" && backend.Data["provider"] == "signoz" && backend.Data["verified"] == true && backend.Group == v.Group, "未核实 SigNoz 实例和数据可用性")
			}
		}
	}
	v.State = in.State
	return r.Save(v, in.Revision)
}

type ruleInput struct {
	Name, Metric, Dimension, Severity, Unit, Operator string
	Source                                            string `json:"source_id"`
	Target                                            string `json:"target_id"`
	Business                                          string `json:"business_id"`
	External                                          string `json:"external_id"`
	Seconds                                           int    `json:"duration_seconds"`
	Escalation                                        int    `json:"escalation_minutes"`
	Threshold, Recovery                               float64
	Channels                                          []string
}

func saveRule(r *Request) any {
	var in ruleInput
	r.Bind(&in)
	source := r.Get("source", in.Source, "read")
	r.Joint(r.Item("source", "read", in.Source), r.Item("source", "manage", in.Source))
	Check(source.State != "active", "变更映射前请切换到测试状态")
	Require(slices.Contains(severity, in.Severity) && IsID(in.Target) && keyPattern.MatchString(in.External) && keyPattern.MatchString(in.Metric) && in.Seconds >= 0 && in.Seconds <= 86400 && in.Escalation >= 0 && in.Escalation <= 1440, "规则、目标、时间或级别无效")
	Require(OneOf(in.Operator, "gt", "lt", "eq", "event"), "条件不支持")
	Require(in.Dimension == "" || keyPattern.MatchString(in.Dimension), "维度无效")
	env := Str(source.Data, "environment")
	var target Record
	switch source.Data["provider"] {
	case "delivery":
		if in.Metric == "ota_timeout" {
			Require(in.Dimension == "terminal" && in.Operator == "event", "OTA 超时须按终端维度接收事件")
			r.Read("delivery", "/ota/"+in.Target, &target)
			Check(target.Data["environment"] == env, "交付项目与来源的环境不一致")
		} else {
			r.Read("delivery", "/projects/"+in.Target, &target)
		}
	case "automation":
		r.Read("automation", "/templates/"+in.Target, &target)
	default:
		r.Read("asset", "/resources/"+in.Target, &target)
		Check(target.Data["environment"] == env, "资产环境不匹配")
	}
	Permit(target.Group == source.Group && target.State == "active")
	if in.Business != "" {
		Require(IsID(in.Business), "业务标识无效")
		var business Record
		r.Read("asset", "/businesses/"+in.Business, &business)
		Permit(business.Data["environment"] == env && business.State == "active" && business.Group == source.Group)
	}
	validateChannels(r, source.Group, in.Channels)
	meta := M{"source_id": source.ID, "environment": env, "external_id": in.External, "target_id": in.Target, "business_id": in.Business,
		"severity": in.Severity, "metric": in.Metric, "threshold": in.Threshold, "recovery": in.Recovery, "unit": in.Unit,
		"operator": in.Operator, "dimension": in.Dimension, "duration_seconds": in.Seconds, "escalation_minutes": in.Escalation, "channels": in.Channels, "mode": "receive_only"}
	return r.Create("rule", in.Name, source.Group, r.Key(source.ID, in.Target, in.External), "active", meta)
}
func validateChannels(r *Request, g string, channels []string) {
	if len(channels) == 0 {
		return
	}
	var opts []M
	r.Platform("connections/options", M{"consumer": g, "group_id": g, "category": "message"}, &opts)
	for _, id := range channels {
		found := false
		for _, o := range opts {
			if id == o["id"] && o["healthy"] == true {
				found = true
			}
		}
		Permit(found)
	}
}
func editRule(r *Request) any {
	var in struct {
		State      string
		Revision   int
		Channels   []string
		Escalation int `json:"escalation_minutes"`
	}
	r.Bind(&in)
	v := r.Get("rule", r.Resource, "manage")
	Require(OneOf(in.State, "active", "disabled") && in.Escalation >= 0 && in.Escalation <= 1440, "状态或升级时间不支持")
	if v.State == "disabled" && in.State == "active" {
		Check(r.Fetch("source", Str(v.Data, "source_id"), false).State != "active", "请先切换到来源测试状态并重新演练")
	}
	validateChannels(r, v.Group, in.Channels)
	v.Data["channels"] = in.Channels
	v.Data["escalation_minutes"] = in.Escalation
	v.State = in.State
	return r.Save(v, in.Revision)
}
func silence(r *Request) any {
	var in struct {
		Start, End     time.Time
		Reason, Cancel string
	}
	r.Bind(&in)
	v := r.Get("rule", r.Resource, "manage")
	if in.Cancel != "" {
		Visible(r.Exec("UPDATE silences SET cancelled_at=now() WHERE id=$1 AND rule_id=$2 AND cancelled_at IS NULL", in.Cancel, v.ID) > 0)
		return nil
	}
	Require(in.Start.Before(in.End) && in.End.After(Now()) && in.End.Sub(in.Start) <= 31*24*time.Hour, "静默期限需在 31 天内")
	return r.One("INSERT INTO silences(rule_id,starts_at,ends_at,reason,owner) VALUES($1,$2,$3,$4,$5) RETURNING *", v.ID, in.Start, in.End, Text(in.Reason, 300), r.Subject)
}
func Configure(s *Server) {
	s.EnableNotifications()
	s.Subscribe(internalEvent)
	s.API("GET", "sources", "source.list", sources)
	s.API("POST", "sources", "source.create", saveSource)
	s.API("PUT", "sources/{id}", "source.configure", sourceState)
	s.API("GET", "sources/{id}/receipts", "source.history", receipts)
	s.API("POST", "sources/{id}/receipts/{receipt}", "source.replay", replay)
	s.Browse("rule", "rules", func(r *Request, v Record) Record {
		if v.Data["metric"] == "ota_timeout" {
			src := r.Fetch("source", Str(v.Data, "source_id"), false)
			v.Data["delivery_active"] = src.State == "active" && src.Data["provider"] == "delivery" && src.Group == v.Group
		}
		v.Data["silences"] = r.Rows("SELECT * FROM silences WHERE rule_id=$1 AND cancelled_at IS NULL AND ends_at>now() ORDER BY starts_at", v.ID)
		return v
	})
	s.API("POST", "rules", "rule.create", saveRule)
	s.API("PUT", "rules/{id}", "rule.update", editRule)
	s.API("POST", "rules/{id}/silences", "rule.silence", silence)
	s.API("GET", "channels", "rule.channels", func(r *Request) any {
		var out []M
		g := r.Query("group")
		r.Platform("connections/options", M{"consumer": g, "group_id": g, "category": "message"}, &out)
		return out
	})
	s.Callback("POST /hooks/alert/ingest", "source.receive", ingest)
	s.API("GET", "evidence", "incident.evidence", evidence)
	s.API("GET", "incidents", "incident.list", list)
	s.API("GET", "incidents/{id}", "incident.read", detail)
	s.API("POST", "incidents/{id}/actions", "incident.action", disposition)
	s.API("POST", "incidents/{id}/notices/{notice}/retry", "incident.retry", retry)
	go scheduled(s)
}
