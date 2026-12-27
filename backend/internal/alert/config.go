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
	Require(OneOf(v.Provider, "signoz", "webhook", "delivery", "automation", "alertmanager"), "未支持此来源")
	if v.Provider == "signoz" {
		Require(IsID(v.Instance), "需登记可观测实例")
	}
	data := M{"provider": v.Provider, "environment": Text(v.Environment, 48), "owner": v.Owner, "instance": v.Instance, "mapping_version": 1}
	if v.Provider == "alertmanager" {
		// Managed by the built-in Alertmanager: the internal callback uses the
		// generated shared bearer token, so no operator hook credential is set.
		data["auth"] = "managed"
		data["configured"] = true
	}
	created := r.Create("source", v.Name, v.Group, r.Key(v.Group, v.Name), "test", data)
	if v.Provider == "alertmanager" {
		if err := applyAlertmanagerConfig(r); err != nil {
			Fail(503, "alertmanager_apply", err.Error())
		}
	}
	return created
}
func sources(r *Request) any {
	seq := r.ListRecords("source")
	for i, v := range seq {
		stats := r.One(`SELECT max(received_at) last_received,count(*) FILTER(WHERE reason!='') pending,
   count(*) FILTER(WHERE stage='test') samples FROM receipts WHERE source_id=$1`, v.ID)
		v.Data["stats"] = stats
		if v.Data["provider"] == "alertmanager" {
			v.Data["endpoint"] = ""
		} else {
			v.Data["endpoint"] = "/hooks/alert/ingest?source=" + v.ID
		}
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
	provider := Str(v.Data, "provider")
	internal := OneOf(provider, "delivery", "automation")
	managed := provider == "alertmanager"
	Check(in.Revision == v.Revision, "来源已变化")
	if in.Method != "" {
		Check(v.State != "active" && !internal && !managed, "请先停用外部来源；Alertmanager 来源由平台托管")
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
			if !managed {
				Check(!r.Exists(`SELECT 1 FROM records a WHERE kind='rule' AND data->>'source_id'=$1 AND state='active' AND NOT EXISTS(
    SELECT 1 FROM verified_sources s WHERE s.source_id=$1 AND s.rule_id=a.id AND s.source_version=$2 AND s.rule_version=a.revision AND s.ended_at IS NOT NULL)`, v.ID, v.Revision), "每条启用规则均需用当前版本完成触发和恢复演练")
				if provider == "signoz" {
					var backend Record
					r.Read("observability", "/instances/"+Str(v.Data, "instance"), &backend)
					Check(backend.State == "active" && backend.Data["provider"] == "signoz" && backend.Data["verified"] == true && backend.Group == v.Group, "未核实 SigNoz 实例和数据可用性")
				}
			}
		}
	}
	v.State = in.State
	saved := r.Save(v, in.Revision)
	if managed {
		if err := applyAlertmanagerConfig(r); err != nil {
			Fail(503, "alertmanager_apply", err.Error())
		}
	}
	return saved
}

type ruleInput struct {
	Name, Metric, Dimension, Severity, Unit, Operator string
	Source                                            string `json:"source_id"`
	Target                                            string `json:"target_id"`
	Business                                          string `json:"business_id"`
	External                                          string `json:"external_id"`
	Seconds                                           int    `json:"duration_seconds"`
	Escalation                                        int    `json:"escalation_minutes"`
	Recurrence                                        *int   `json:"recurrence_window_seconds"`
	Threshold, Recovery                               float64
	Channels                                          []string
}

// validateRuleTarget checks the asset/delivery/automation scope for a rule's
// target and optional business. Shared by creation and semantic edits so a
// target replacement cannot be introduced by editing an existing rule.
func validateRuleTarget(r *Request, source Record, targetID, metric, business string) {
	env := Str(source.Data, "environment")
	var target Record
	switch source.Data["provider"] {
	case "delivery":
		if metric == "ota_timeout" {
			r.Read("delivery", "/ota/"+targetID, &target)
			Check(target.Data["environment"] == env, "交付项目与来源的环境不一致")
		} else {
			r.Read("delivery", "/projects/"+targetID, &target)
		}
	case "automation":
		r.Read("automation", "/templates/"+targetID, &target)
	default:
		r.Read("asset", "/resources/"+targetID, &target)
		Check(target.Data["environment"] == env, "资产环境不匹配")
	}
	Permit(target.Group == source.Group && target.State == "active")
	if business != "" {
		Require(IsID(business), "业务标识无效")
		var owner Record
		r.Read("asset", "/businesses/"+business, &owner)
		Permit(owner.Data["environment"] == env && owner.State == "active" && owner.Group == source.Group)
	}
}

func saveRule(r *Request) any {
	var in ruleInput
	r.Bind(&in)
	source := r.Get("source", in.Source, "read")
	r.Joint(r.Item("source", "read", in.Source), r.Item("source", "manage", in.Source))
	Check(source.State != "active", "变更映射前请切换到测试状态")
	window := DefaultRecurrenceWindowSeconds
	if in.Recurrence != nil {
		window = *in.Recurrence
	}
	Require(slices.Contains(severity, in.Severity) && IsID(in.Target) && keyPattern.MatchString(in.External) && keyPattern.MatchString(in.Metric) && in.Seconds >= 0 && in.Seconds <= 86400 && in.Escalation >= 0 && in.Escalation <= 1440 && window >= 0 && window <= MaxRecurrenceWindowSeconds, "规则、目标、时间或级别无效")
	Require(OneOf(in.Operator, "gt", "lt", "eq", "event"), "条件不支持")
	Require(in.Dimension == "" || keyPattern.MatchString(in.Dimension), "维度无效")
	env := Str(source.Data, "environment")
	if source.Data["provider"] == "delivery" && in.Metric == "ota_timeout" {
		Require(in.Dimension == "terminal" && in.Operator == "event", "OTA 超时须按终端维度接收事件")
	}
	validateRuleTarget(r, source, in.Target, in.Metric, in.Business)
	validateChannels(r, source.Group, in.Channels)
	meta := M{"source_id": source.ID, "environment": env, "external_id": in.External, "target_id": in.Target, "business_id": in.Business,
		"severity": in.Severity, "metric": in.Metric, "threshold": in.Threshold, "recovery": in.Recovery, "unit": in.Unit,
		"operator": in.Operator, "dimension": in.Dimension, "duration_seconds": in.Seconds, "escalation_minutes": in.Escalation, "channels": in.Channels, "mode": "receive_only",
		"recurrence_window_seconds": window, "semantic_version": 1}
	meta["semantic_hash"] = semanticFingerprint(meta)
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
		State      *string   `json:"state"`
		Revision   int       `json:"revision"`
		Name       *string   `json:"name"`
		Source     *string   `json:"source_id"`
		Channels   *[]string `json:"channels"`
		Escalation *int      `json:"escalation_minutes"`
		Recurrence *int      `json:"recurrence_window_seconds"`
		Target     *string   `json:"target_id"`
		External   *string   `json:"external_id"`
		Metric     *string   `json:"metric"`
		Unit       *string   `json:"unit"`
		Operator   *string   `json:"operator"`
		Threshold  *float64  `json:"threshold"`
		Recovery   *float64  `json:"recovery"`
		Duration   *int      `json:"duration_seconds"`
		Severity   *string   `json:"severity"`
		Dimension  *string   `json:"dimension"`
		Business   *string   `json:"business_id"`
	}
	r.Bind(&in)
	v := r.Get("rule", r.Resource, "manage")
	next := cloneM(v.Data)
	if in.Source != nil {
		Require(*in.Source == Str(v.Data, "source_id"), "规则来源不可变更")
	}
	if in.State != nil {
		Require(OneOf(*in.State, "active", "disabled"), "状态或升级时间不支持")
		if v.State == "disabled" && *in.State == "active" {
			Check(r.Fetch("source", Str(v.Data, "source_id"), false).State != "active", "请先切换到来源测试状态并重新演练")
		}
		v.State = *in.State
	}
	if in.Name != nil {
		v.Name = Text(*in.Name, 160)
	}
	if in.Escalation != nil {
		Require(*in.Escalation >= 0 && *in.Escalation <= 1440, "状态或升级时间不支持")
		next["escalation_minutes"] = *in.Escalation
	}
	if in.Recurrence != nil {
		Require(*in.Recurrence >= 0 && *in.Recurrence <= MaxRecurrenceWindowSeconds, "复发窗口不支持")
		next["recurrence_window_seconds"] = *in.Recurrence
	} else if _, ok := next["recurrence_window_seconds"]; !ok {
		next["recurrence_window_seconds"] = DefaultRecurrenceWindowSeconds
	}
	if in.Channels != nil {
		validateChannels(r, v.Group, *in.Channels)
		next["channels"] = *in.Channels
	}
	if in.External != nil {
		Require(keyPattern.MatchString(*in.External), "来源规则 ID 无效")
		next["external_id"] = *in.External
	}
	if in.Metric != nil {
		Require(keyPattern.MatchString(*in.Metric), "指标或条件无效")
		next["metric"] = *in.Metric
	}
	if in.Unit != nil {
		Require(len(*in.Unit) <= 32, "单位无效")
		next["unit"] = *in.Unit
	}
	if in.Operator != nil {
		Require(OneOf(*in.Operator, "gt", "lt", "eq", "event"), "条件不支持")
		next["operator"] = *in.Operator
	}
	if in.Threshold != nil {
		next["threshold"] = *in.Threshold
	}
	if in.Recovery != nil {
		next["recovery"] = *in.Recovery
	}
	if in.Duration != nil {
		Require(*in.Duration >= 0 && *in.Duration <= 86400, "持续时间无效")
		next["duration_seconds"] = *in.Duration
	}
	if in.Severity != nil {
		Require(slices.Contains(severity, *in.Severity), "级别无效")
		next["severity"] = *in.Severity
	}
	if in.Dimension != nil {
		Require(*in.Dimension == "" || keyPattern.MatchString(*in.Dimension), "维度无效")
		next["dimension"] = *in.Dimension
	}
	if in.Business != nil {
		next["business_id"] = *in.Business
	}
	if in.Target != nil {
		Require(IsID(*in.Target), "目标无效")
		next["target_id"] = *in.Target
	}
	if semanticFingerprint(next) != semanticFingerprint(v.Data) {
		// A semantic edit changes the rule's scope or condition. Re-check it
		// with the same rules as creation; it then opens a new semantic epoch.
		Require(IsID(Str(next, "target_id")) && keyPattern.MatchString(Str(next, "metric")) && keyPattern.MatchString(Str(next, "external_id")), "规则、目标、时间或级别无效")
		Require(OneOf(Str(next, "operator"), "gt", "lt", "eq", "event"), "条件不支持")
		Require(Str(next, "dimension") == "" || keyPattern.MatchString(Str(next, "dimension")), "维度无效")
		duration := intField(next, "duration_seconds", 0)
		Require(slices.Contains(severity, Str(next, "severity")) && duration >= 0 && duration <= 86400, "规则、目标、时间或级别无效")
		source := r.Fetch("source", Str(v.Data, "source_id"), false)
		if source.Data["provider"] == "delivery" && Str(next, "metric") == "ota_timeout" {
			Require(Str(next, "dimension") == "terminal" && Str(next, "operator") == "event", "OTA 超时须按终端维度接收事件")
		}
		validateRuleTarget(r, source, Str(next, "target_id"), Str(next, "metric"), Str(next, "business_id"))
	}
	stampRuleSemantics(v.Data, next)
	v.Data = next
	oldKey := ""
	Must(r.Row("SELECT coalesce(natural_key,'') FROM records WHERE id=$1", v.ID).Scan(&oldKey))
	newKey := r.Key(Str(next, "source_id"), Str(next, "target_id"), Str(next, "external_id"))
	if newKey != oldKey {
		Check(!r.Exists("SELECT 1 FROM records WHERE kind='rule' AND natural_key=$1 AND deleted_at IS NULL AND id<>$2", newKey, v.ID), "已存在相同来源、目标与外部规则 ID 的规则")
	}
	saved := r.Save(v, in.Revision)
	if newKey != oldKey {
		r.Exec("UPDATE records SET natural_key=$1 WHERE id=$2", newKey, v.ID)
	}
	return saved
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
	s.Callback("POST /hooks/alert/alertmanager", "source.receive", ingestAlertmanager)
	s.API("GET", "alertmanager", "alertmanager.read", getAlertmanager)
	s.API("PUT", "alertmanager", "alertmanager.configure", putAlertmanager)
	s.API("POST", "alertmanager/apply", "alertmanager.apply", applyAlertmanager)
	s.API("GET", "alertmanager/silences", "alertmanager.silence.list", listAlertmanagerSilences)
	s.API("POST", "alertmanager/silences", "alertmanager.silence", createAlertmanagerSilence)
	s.API("DELETE", "alertmanager/silences/{id}", "alertmanager.silence.cancel", deleteAlertmanagerSilence)
	s.API("GET", "evidence", "incident.evidence", evidence)
	s.API("GET", "incidents", "incident.list", list)
	s.API("GET", "incidents/{id}", "incident.read", detail)
	s.API("POST", "incidents/{id}/actions", "incident.action", disposition)
	s.API("POST", "incidents/{id}/notices/{notice}/retry", "incident.retry", retry)
	go scheduled(s)
	go alertmanagerLoop(s)
}
