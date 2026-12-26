package aiops

import (
	"regexp"
	"slices"
	"strings"

	"github.com/xuboboo/AIOps/backend/internal/aiops/analysis"
	"github.com/xuboboo/AIOps/backend/internal/aiops/guard"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

type Policy struct {
	Minutes    int                           `json:"minutes"`
	MaxTargets int                           `json:"max_targets"`
	MaxQueries int                           `json:"max_queries"`
	Timeout    int                           `json:"timeout_seconds"`
	Retention  int                           `json:"retention_days"`
	MaxModels  int                           `json:"max_models"`
	Trust      string                        `json:"trust"`
	Model      string                        `json:"model_id"`
	Version    int                           `json:"model_version"`
	Thresholds map[string]analysis.Threshold `json:"thresholds"`
}

func groupAccess(r *Request, g string, action string) {
	Permit(IsID(g) && slices.Contains(r.Identity.Groups, g))
	d := r.Joint(r.Item("group", action, g))
	Permit(slices.Contains(d.Groups, g))
}
func myGroups(r *Request, action string) []string {
	items := []p.Item{}
	for _, g := range r.Identity.Groups {
		items = append(items, r.Item("group", action, g))
	}
	out := []string{}
	for i, d := range r.Batch(items) {
		if d.Allow && slices.Contains(d.Groups, items[i].ID) {
			out = append(out, items[i].ID)
		}
	}
	return out
}
func policy(r *Request, g string) (Policy, int) {
	row := r.One(`SELECT body,CASE WHEN group_id='defaults' THEN 0 ELSE revision END revision FROM policies
 WHERE group_id='defaults' OR group_id=$1 ORDER BY group_id=$1 DESC,revision DESC LIMIT 1`, g)
	return As[Policy](row["body"]), int(row["revision"].(int32))
}

var metricRE = regexp.MustCompile(`^aiops_[a-z0-9_]{1,72}$`)

func settings(r *Request) any {
	g := r.Query("group")
	if r.R.Method == "GET" {
		groupAccess(r, g, "settings")
		cfg, rev := policy(r, g)
		var models []M
		r.Platform("models/options", M{"group_id": g, "consumer": g}, &models)
		return M{"policy": cfg, "revision": rev, "models": models, "external_allowed": false, "local_allowed": true, "mode": "read_only",
			"history": r.Rows("SELECT revision,actor,at FROM policies WHERE group_id=$1 ORDER BY revision DESC", g)}
	}
	groupAccess(r, g, "configure")
	var v struct {
		Revision int
		Rollback int
		Policy   Policy
	}
	r.Bind(&v)
	r.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "policy-"+g)
	_, current := policy(r, g)
	Check(current == v.Revision, "策略版本已变化")
	cfg := v.Policy
	if v.Rollback > 0 {
		cfg = As[Policy](r.One("SELECT body FROM policies WHERE group_id=$1 AND revision=$2", g, v.Rollback)["body"])
		r.Action = "policy.rollback"
	}
	Require(cfg.MaxTargets > 0 && cfg.MaxTargets <= r.S.Config.Current().Budget && cfg.MaxQueries >= 4 && cfg.MaxQueries <= 64 && cfg.Minutes >= 1 && cfg.Minutes <= 720 && cfg.Timeout > 1 && cfg.Timeout <= 25 && cfg.Retention >= 1 && cfg.Retention <= 365 && cfg.MaxModels >= 0 && cfg.MaxModels <= 3 && len(cfg.Thresholds) < 64, "调查预算、窗口或保留期无效")
	for key, entry := range cfg.Thresholds {
		Require(metricRE.MatchString(key) && entry.Value >= 0, "阈值配置无效")
	}
	if cfg.Model != "" {
		var choices []M
		r.Platform("models/options", M{"group_id": g, "consumer": g}, &choices)
		ok := false
		for _, o := range choices {
			if o["model_id"] == cfg.Model && int(o["version"].(float64)) == cfg.Version && o["healthy"] == true {
				ok = o["local"] == true
			}
		}
		// An investigation may only ever reach the deployment's own inference
		// server. The level records what the platform confirmed about the endpoint.
		Require(ok, "只能选择当前可用的本机推理模型，外部模型未放行")
		Require(cfg.MaxModels >= 1, "启用本机模型时，每次调查的调用额度须为 1 到 3")
		cfg.Trust = "M3"
	} else {
		Require(cfg.MaxModels == 0, "未选择模型时调用额度须为 0")
		cfg.Version = 0
		cfg.Trust = "M0"
	}
	r.Exec("INSERT INTO policies(group_id,revision,body,actor) VALUES($1,$2,$3,$4)", g, current+1, cfg, r.Subject)
	r.Exec("SELECT pg_notify('policy_change',$1)", g)
	r.Resource = g
	return M{"revision": current + 1, "external_allowed": false}
}
func preview(r *Request) any {
	var v struct {
		Group  string `json:"group_id"`
		Sample string
	}
	r.Bind(&v)
	groupAccess(r, v.Group, "settings")
	Require(len(v.Sample) <= 64<<10, "预览样本过大")
	return M{"tags": guard.Classify(v.Sample), "network_requests": 0, "disposition": "blocked", "reason": "未放行外发", "stored": false}
}
func stats(r *Request) any {
	g := r.Query("group")
	groupAccess(r, g, "stats")
	row := r.One(`SELECT count(*) requests,count(*) FILTER(WHERE status='insufficient') insufficient,
  count(*) FILTER(WHERE status='degraded') degraded, count(*) FILTER(WHERE reason='model_blocked') blocked,
  percentile_cont(0.5) WITHIN GROUP (ORDER BY duration_ms) median_ms,percentile_cont(0.95) WITHIN GROUP (ORDER BY duration_ms) p95_ms
  FROM analysis_run WHERE group_id=$1 AND expires_at>now()`, g)
	row["usage"] = r.One(`SELECT count(*) calls,sum(m.in_tokens) input_tokens,sum(m.out_tokens) output_tokens,
  sum(cost) known_cost,count(*) FILTER(WHERE cost IS NULL) unknown_cost,count(*) FILTER(WHERE outcome!='ok') failed
  FROM analysis_run a JOIN model_attempts m ON a.id=m.analysis_id WHERE a.group_id=$1 AND expires_at>now()`, g)
	row["feedback"] = r.One("SELECT count(*) total,count(*) FILTER(WHERE helpful) positive FROM feedback f JOIN analysis_run a ON a.id=f.analysis_id WHERE group_id=$1 AND expires_at>now()", g)
	return row
}
func normalizeName(v string) string {
	name := Text(v, 80)
	if len(guard.Classify(name)) > 0 || strings.ContainsAny(name, "<>") {
		Fail(400, "restricted", "请使用不含敏感信息的标题")
	}
	return name
}
