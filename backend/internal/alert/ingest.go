package alert

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

type Observation struct {
	Rule        string    `json:"rule_id,omitempty"`
	Status      string    `json:"status"`
	Target      string    `json:"target_id"`
	External    string    `json:"external_id"`
	Environment string    `json:"environment"`
	Dimension   string    `json:"dimension"`
	Started     time.Time `json:"startsAt"`
	Ended       time.Time `json:"endsAt"`
	Observed    time.Time `json:"observed_at"`
	Value       *float64  `json:"value,omitempty"`
}
type incoming struct {
	Alerts []struct {
		Status                        string
		Labels                        map[string]string
		StartsAt, EndsAt, Fingerprint string
		Annotations                   map[string]string
	} `json:"alerts"`
	Truncated int `json:"truncatedAlerts"`
}

func parseTime(s string) time.Time { t, _ := time.Parse(time.RFC3339Nano, s); return t.UTC() }
func safeLabel(s string) string {
	if !keyPattern.MatchString(s) {
		return ""
	}
	return s
}
func ingest(r *Request) any {
	id := r.Query("source")
	r.Resource = id
	r.VerifyHook(id)
	source := r.Fetch("source", id, true)
	Permit(source.State != "disabled" && source.Data["configured"] == true && OneOf(Str(source.Data, "provider"), "signoz", "webhook"))
	return ingestPayload(r, source, parseIncoming(r))
}

func parseIncoming(r *Request) incoming {
	var body incoming
	Require(json.Unmarshal(r.Raw(), &body) == nil && len(body.Alerts) > 0 && len(body.Alerts) <= 100 && body.Truncated == 0, "回调需包含完整的 1 至 100 条告警")
	return body
}

func ingestPayload(r *Request, source Record, body incoming) any {
	results := []M{}
	for index, entry := range body.Alerts {
		labels := entry.Labels
		env := labels["aiops_environment"]
		if env != "" {
			Permit(env == source.Data["environment"])
		}
		sig := Observation{Status: safeLabel(entry.Status), Target: labels["aiops_target_id"], External: safeLabel(labels["aiops_rule_id"]), Environment: env, Dimension: safeLabel(labels["aiops_dimension"]), Started: parseTime(entry.StartsAt), Ended: parseTime(entry.EndsAt), Observed: parseTime(entry.Annotations["observed_at"])}
		if !IsID(sig.Target) {
			sig.Target = ""
		}
		if val, e := strconv.ParseFloat(entry.Annotations["value"], 64); e == nil && !math.IsInf(val, 0) && !math.IsNaN(val) {
			sig.Value = &val
		}
		msg := Digest(JSON([]any{sig, entry.Fingerprint}))
		if identity := r.R.Header.Get("X-Event-ID"); identity != "" {
			Require(len(identity) <= 180, "来源消息号过长")
			msg = Hash(fmt.Sprintf("%s:%d", identity, index))
		}
		results = append(results, accept(r, source, sig, msg))
	}
	return M{"stage": source.State, "items": results}
}

func accept(r *Request, s Record, in Observation, message string) M {
	digest := Digest(JSON(in))
	row := r.Rows(`INSERT INTO receipts(source_id,message_id,digest,stage,fields,kind)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING RETURNING id`, s.ID, message, digest, s.State, in, in.Status)
	if len(row) == 0 {
		prev := r.One("SELECT * FROM receipts WHERE source_id=$1 AND message_id=$2 AND stage=$3", s.ID, message, s.State)
		Check(prev["digest"] == digest, "消息标识对应了不同观测")
		return M{"receipt": prev["id"], "duplicate": true}
	}
	return mapObservation(r, s, in, Str(row[0], "id"))
}
func mapObservation(r *Request, s Record, in Observation, receipt string) M {
	reject := func(msg string) M {
		r.Exec("UPDATE receipts SET reason=$1 WHERE id=$2", msg, receipt)
		return M{"receipt": receipt, "status": "pending"}
	}
	if !OneOf(in.Status, "firing", "resolved") || in.Started.IsZero() || in.Target == "" || in.Environment == "" || in.External == "" {
		return reject("缺少目标、规则、环境或有效状态时间")
	}
	Permit(in.Environment == s.Data["environment"])
	if !r.Exists("SELECT 1 FROM records WHERE kind='rule' AND deleted_at IS NULL AND data->>'source_id'=$1 AND data->>'target_id'=$2", s.ID, in.Target) {
		// An unknown target cannot be introduced by replaying a message.
		Fail(403, "scope", "来源范围不匹配")
	}
	candidates := r.Candidates([]string{"rule"}, "state='active' AND data->>'source_id'=$2 AND data->>'target_id'=$3 AND data->>'external_id'=$4", s.ID, in.Target, in.External)
	if len(candidates) != 1 {
		return reject("未能唯一匹配启用的规则")
	}
	rule := candidates[0]
	Permit(rule.Group == s.Group)
	if rule.Data["dimension"] != "" && in.Dimension == "" {
		return reject("缺少稳定维度")
	}
	if rule.Data["dimension"] == "" {
		in.Dimension = ""
	}
	if in.Status == "resolved" && (in.Ended.IsZero() || in.Ended.Before(in.Started)) {
		return reject("无法判定恢复时间")
	}
	if in.Started.After(Now().Add(time.Minute)) || in.Ended.After(Now().Add(time.Minute)) || in.Observed.After(Now().Add(time.Minute)) || !in.Observed.IsZero() && in.Observed.Before(in.Started) {
		return reject("来源时钟异常")
	}
	if s.State == "test" {
		if in.Status == "firing" {
			r.Exec(`INSERT INTO verified_sources(source_id,rule_id,source_version,rule_version,started_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, s.ID, rule.ID, s.Revision, rule.Revision, in.Started)
		} else if r.Exec(`UPDATE verified_sources SET ended_at=coalesce(ended_at,$1) WHERE source_id=$2 AND rule_id=$3
    AND source_version=$4 AND rule_version=$5 AND started_at=$6`, in.Ended, s.ID, rule.ID, s.Revision, rule.Revision, in.Started) == 0 {
			return reject("尚无相同开始时间的触发演练")
		}
		r.Exec("UPDATE receipts SET reason='',rule_id=$1 WHERE id=$2", rule.ID, receipt)
		return M{"status": "test", "receipt": receipt}
	}
	Check(s.State == "active", "来源未激活")
	incident, episode, reason := applyObservation(r, s, rule, in)
	if reason != "" {
		return reject(reason)
	}
	r.Exec("UPDATE receipts SET reason='',rule_id=$1,incident_id=$2,episode_id=$3 WHERE id=$4", rule.ID, incident, episode, receipt)
	return M{"status": "accepted", "receipt": receipt}
}
func receipts(r *Request) any {
	r.Get("source", r.Resource, "manage")
	rows := r.Rows("SELECT id,stage,reason,rule_id,episode_id,incident_id,kind,fields,received_at,replayed_at FROM receipts WHERE source_id=$1 ORDER BY received_at DESC", r.Resource)
	return r.List(rows)
}
func replay(r *Request) any {
	s := r.Get("source", r.Resource, "manage")
	id := r.Param("receipt")
	row := r.One("SELECT * FROM receipts WHERE id=$1 AND source_id=$2 AND reason<>'' AND stage=$3 FOR UPDATE", id, s.ID, s.State)
	r.Exec("UPDATE receipts SET replayed_at=now() WHERE id=$1", id)
	return mapObservation(r, s, As[Observation](row["fields"]), id)
}
func internalEvent(r *Request, ev p.Event) {
	Permit(OneOf(r.Peer, "delivery", "automation"))
	Permit(ev.Type == r.Peer+".failure.escalated.v1" || r.Peer == "delivery" && OneOf(ev.Type, "delivery.ota.timeout.v1", "delivery.ota.recovered.v1"))
	in := As[Observation](ev.Data)
	if strings.HasPrefix(ev.Type, "delivery.ota.") {
		Require(IsID(in.Rule) && IsID(in.Dimension), "需要指定超时规则与终端")
	}
	Require(IsID(in.Target) && keyPattern.MatchString(in.External) && in.Dimension == safeLabel(in.Dimension), "内部事件标识无效")
	if strings.Contains(ev.Type, ".recovered.") {
		Require(in.Status == "resolved", "期望恢复事件")
	} else {
		Require(in.Status == "firing", "期望触发事件")
	}
	rules := r.Candidates([]string{"rule"}, "state='active' AND data->>'external_id'=$2 AND data->>'target_id'=$3 AND data->>'environment'=$4", in.External, in.Target, in.Environment)
	for _, rule := range rules {
		if strings.HasPrefix(ev.Type, "delivery.ota.") && (rule.ID != in.Rule || rule.Data["metric"] != "ota_timeout" || rule.Data["dimension"] != "terminal") {
			continue
		}
		if !strings.HasPrefix(ev.Type, "delivery.ota.") && rule.Data["metric"] == "ota_timeout" {
			continue
		}
		s := r.Fetch("source", Str(rule.Data, "source_id"), true)
		if s.State != "active" || s.Data["provider"] != r.Peer {
			continue
		}
		accept(r, s, in, Hash(ev.ID))
	}
}
