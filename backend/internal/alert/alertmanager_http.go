package alert

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

var amSilenceNameRE = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,127}$`)

// requireAlertmanagerPermission authorizes a global Alertmanager capability via
// any group resource on which the current user holds the matching permission.
// Alertmanager is a single managed instance, so its control plane permissions
// are intentionally granted at group scope rather than per-record.
func requireAlertmanagerPermission(r *Request, actions ...string) {
	for _, action := range actions {
		perm := "alert.alertmanager." + action
		groups := r.Identity.Groups
		items := make([]p.Item, 0, len(groups))
		for _, group := range groups {
			items = append(items, p.Item{Permission: perm, Type: "group", ID: group})
		}
		if len(items) == 0 {
			continue
		}
		for _, d := range r.Batch(items) {
			if d.Allow {
				return
			}
		}
	}
	Permit(false)
}

func alertmanagerStatusM() M {
	m := M{"reachable": false, "public_port": alertmanagerPublicPort(), "token_configured": true}
	if _, err := readAlertmanagerToken(); err != nil {
		m["token_configured"] = false
	}
	status, body, err := alertmanagerHTTP("GET", "/api/v2/status", nil)
	if err != nil {
		m["error"] = "Alertmanager 不可达，请确认服务已启动"
		return m
	}
	if status != 200 {
		m["error"] = fmt.Sprintf("Alertmanager 状态接口返回 HTTP %d", status)
		return m
	}
	var st struct {
		VersionInfo struct {
			Version string `json:"version"`
		} `json:"versionInfo"`
		Uptime string `json:"uptime"`
	}
	if err := json.Unmarshal(body, &st); err != nil {
		m["error"] = "Alertmanager 状态响应无效"
		return m
	}
	m["reachable"] = true
	m["version"] = st.VersionInfo.Version
	m["uptime"] = st.Uptime
	return m
}

func getAlertmanager(r *Request) any {
	requireAlertmanagerPermission(r, "read", "configure", "silence")
	settings := loadAlertmanagerSettings(r)
	sources := loadAlertmanagerSources(r)
	selected, duplicates, warnings := planAlertmanagerRoutes(sources)
	active := map[string]bool{}
	for _, src := range selected {
		active[src.ID] = true
	}
	display := make([]amSource, 0, len(sources))
	for _, src := range sources {
		src.Receiver = amReceiverName(src.ID)
		src.RouteActive = active[src.ID]
		display = append(display, src)
	}
	if len(sources) == 0 {
		warnings = append(warnings, "尚未配置 Alertmanager 来源；请在“外部告警接入”新增类型为 Alertmanager 的来源")
	}
	if settings.ApplyError != "" {
		warnings = append(warnings, "最近一次应用失败："+settings.ApplyError)
	}
	return M{
		"settings": settings, "status": alertmanagerStatusM(),
		"sources": display, "duplicates": duplicates, "warnings": warnings,
	}
}

func putAlertmanager(r *Request) any {
	requireAlertmanagerPermission(r, "configure")
	var in struct {
		Revision              int             `json:"revision"`
		GroupBy               []string        `json:"group_by"`
		GroupWaitSeconds      int             `json:"group_wait_seconds"`
		GroupIntervalSeconds  int             `json:"group_interval_seconds"`
		RepeatIntervalSeconds int             `json:"repeat_interval_seconds"`
		ResolveTimeoutSeconds int             `json:"resolve_timeout_seconds"`
		InhibitRules          []AMInhibitRule `json:"inhibit_rules"`
	}
	r.Bind(&in)
	current := loadAlertmanagerSettings(r)
	Check(in.Revision == current.Revision, "Alertmanager 策略已变化，请刷新后重试")
	next := AMSettings{
		Revision: current.Revision, GroupBy: in.GroupBy,
		GroupWaitSeconds: in.GroupWaitSeconds, GroupIntervalSeconds: in.GroupIntervalSeconds,
		RepeatIntervalSeconds: in.RepeatIntervalSeconds, ResolveTimeoutSeconds: in.ResolveTimeoutSeconds,
		InhibitRules: in.InhibitRules,
	}
	normalizeAlertmanagerSettings(&next)
	if msg := validateAlertmanagerSettings(next); msg != "" {
		Fail(400, "alertmanager_config", msg)
	}
	if r.Exec(`UPDATE alertmanager_settings SET group_by=$1,group_wait_seconds=$2,group_interval_seconds=$3,
 repeat_interval_seconds=$4,resolve_timeout_seconds=$5,inhibit_rules=$6::jsonb,updated_by=$7,updated_at=clock_timestamp(),revision=revision+1
 WHERE id=true AND revision=$8`, next.GroupBy, next.GroupWaitSeconds, next.GroupIntervalSeconds, next.RepeatIntervalSeconds,
		next.ResolveTimeoutSeconds, string(JSON(next.InhibitRules)), r.Subject, in.Revision) == 0 {
		Check(false, "Alertmanager 策略已变化，请刷新后重试")
	}
	if err := applyAlertmanagerConfig(r); err != nil {
		Fail(503, "alertmanager_apply", err.Error())
	}
	r.Diff = M{"group_by": len(next.GroupBy), "inhibit_rules": len(next.InhibitRules)}
	return getAlertmanager(r)
}

func applyAlertmanager(r *Request) any {
	requireAlertmanagerPermission(r, "configure")
	if err := applyAlertmanagerConfig(r); err != nil {
		Fail(503, "alertmanager_apply", err.Error())
	}
	return getAlertmanager(r)
}

// ----------------------------------------------------------------- silences --

type amSilenceMatcher struct {
	IsEqual bool   `json:"isEqual"`
	IsRegex bool   `json:"isRegex"`
	Name    string `json:"name"`
	Value   string `json:"value"`
}
type amSilenceStatus struct {
	State string `json:"state"`
}
type amSilence struct {
	ID        string             `json:"id"`
	Status    amSilenceStatus    `json:"status"`
	UpdatedAt time.Time          `json:"updatedAt"`
	Comment   string             `json:"comment"`
	CreatedBy string             `json:"createdBy"`
	EndsAt    time.Time          `json:"endsAt"`
	Matchers  []amSilenceMatcher `json:"matchers"`
	StartsAt  time.Time          `json:"startsAt"`
}

type amSilenceInputMatcher struct {
	Name     string `json:"name"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
}

type amSilenceRequest struct {
	Matchers []amSilenceInputMatcher `json:"matchers"`
	StartsAt time.Time               `json:"starts_at"`
	EndsAt   time.Time               `json:"ends_at"`
	Comment  string                  `json:"comment"`
}

func validateSilenceRequest(in amSilenceRequest) (starts, ends time.Time, comment, msg string) {
	if len(in.Matchers) < 1 || len(in.Matchers) > amMaxSilenceMatchers {
		return starts, ends, comment, fmt.Sprintf("静默匹配器需为 1 到 %d 条", amMaxSilenceMatchers)
	}
	for _, m := range in.Matchers {
		if !amSilenceNameRE.MatchString(strings.TrimSpace(m.Name)) {
			return starts, ends, comment, "静默匹配器的标签名无效"
		}
		if !OneOf(m.Operator, "=", "!=", "=~", "!~") {
			return starts, ends, comment, "静默匹配器的匹配符仅支持 =、!=、=~、!~"
		}
		if m.Value == "" || utf8.RuneCountInString(m.Value) > 256 {
			return starts, ends, comment, "静默匹配器的匹配值不能为空且不超过 256 个字符"
		}
		for _, ch := range m.Value {
			if ch < 0x20 || ch == 0x7f {
				return starts, ends, comment, "静默匹配器的匹配值不能包含控制字符"
			}
		}
		if m.Operator == "=~" || m.Operator == "!~" {
			if _, err := regexp.Compile(m.Value); err != nil {
				return starts, ends, comment, "静默匹配器的正则表达式无效"
			}
		}
	}
	now := Now()
	if in.StartsAt.IsZero() || in.EndsAt.IsZero() {
		return starts, ends, comment, "开始和结束时间不能为空"
	}
	start, end := in.StartsAt.UTC(), in.EndsAt.UTC()
	if !start.Before(end) {
		return starts, ends, comment, "结束时间必须晚于开始时间"
	}
	if !end.After(now) {
		return starts, ends, comment, "结束时间必须晚于当前时间"
	}
	if start.Before(now) {
		start = now
	}
	if end.Sub(now) > amMaxSilenceDuration {
		return starts, ends, comment, "静默期限最长 31 天"
	}
	text := strings.TrimSpace(in.Comment)
	if text == "" || utf8.RuneCountInString(text) > 300 {
		return starts, ends, comment, "静默原因必填且不超过 300 个字符"
	}
	for _, ch := range text {
		if ch < 0x20 && ch != '\n' && ch != '\t' {
			return starts, ends, comment, "静默原因包含无效字符"
		}
	}
	return start, end, text, ""
}

func listAlertmanagerSilences(r *Request) any {
	requireAlertmanagerPermission(r, "read", "silence")
	status, body, err := alertmanagerHTTP("GET", "/api/v2/silences", nil)
	if err != nil {
		Fail(503, "alertmanager_unavailable", "Alertmanager 暂不可用，请确认服务已启动")
	}
	if status != 200 {
		Fail(503, "alertmanager_unavailable", fmt.Sprintf("Alertmanager 返回 HTTP %d", status))
	}
	var rows []amSilence
	if err := json.Unmarshal(body, &rows); err != nil {
		Fail(503, "alertmanager_invalid", "Alertmanager 静默响应无效")
	}
	all := r.Query("all") == "1"
	items := make([]M, 0, len(rows))
	for _, row := range rows {
		state := strings.ToLower(row.Status.State)
		if state == "" {
			now := Now()
			switch {
			case !row.EndsAt.After(now):
				state = "expired"
			case row.StartsAt.After(now):
				state = "pending"
			default:
				state = "active"
			}
		}
		if !all && state != "active" && state != "pending" {
			continue
		}
		matchers := make([]M, 0, len(row.Matchers))
		for _, m := range row.Matchers {
			matchers = append(matchers, M{"name": m.Name, "value": m.Value, "isEqual": m.IsEqual, "isRegex": m.IsRegex})
		}
		items = append(items, M{"id": row.ID, "state": state, "matchers": matchers, "startsAt": row.StartsAt,
			"endsAt": row.EndsAt, "updatedAt": row.UpdatedAt, "createdBy": row.CreatedBy, "comment": row.Comment})
	}
	sort.SliceStable(items, func(i, j int) bool {
		pi, pj := amSilencePriority(Str(items[i], "state")), amSilencePriority(Str(items[j], "state"))
		if pi != pj {
			return pi < pj
		}
		return items[i]["endsAt"].(time.Time).After(items[j]["endsAt"].(time.Time))
	})
	if len(items) > 200 {
		items = items[:200]
	}
	return M{"items": items, "total": len(items)}
}
func amSilencePriority(state string) int {
	switch state {
	case "active":
		return 0
	case "pending":
		return 1
	default:
		return 2
	}
}

func createAlertmanagerSilence(r *Request) any {
	requireAlertmanagerPermission(r, "silence")
	var in amSilenceRequest
	r.Bind(&in)
	start, end, comment, msg := validateSilenceRequest(in)
	if msg != "" {
		Fail(400, "alertmanager_silence", msg)
	}
	matchers := make([]M, 0, len(in.Matchers))
	for _, m := range in.Matchers {
		regex := m.Operator == "=~" || m.Operator == "!~"
		equal := m.Operator == "=" || m.Operator == "=~"
		matchers = append(matchers, M{"name": strings.TrimSpace(m.Name), "value": m.Value, "isRegex": regex, "isEqual": equal})
	}
	payload := M{"matchers": matchers, "startsAt": start.Format(time.RFC3339Nano), "endsAt": end.Format(time.RFC3339Nano),
		"createdBy": r.Subject, "comment": comment}
	status, body, err := alertmanagerHTTP("POST", "/api/v2/silences", payload)
	if err != nil {
		Fail(503, "alertmanager_unavailable", "Alertmanager 暂不可用，请确认服务已启动")
	}
	if status < 200 || status >= 300 {
		Fail(400, "alertmanager_silence", fmt.Sprintf("Alertmanager 拒绝了静默请求（HTTP %d）", status))
	}
	var out struct {
		SilenceID string `json:"silenceID"`
	}
	if err := json.Unmarshal(body, &out); err != nil || !IsID(out.SilenceID) {
		Fail(503, "alertmanager_invalid", "Alertmanager 未返回有效静默标识")
	}
	r.Resource = out.SilenceID
	r.Status = 201
	state := "active"
	if start.After(Now()) {
		state = "pending"
	}
	return M{"id": out.SilenceID, "state": state}
}

func deleteAlertmanagerSilence(r *Request) any {
	requireAlertmanagerPermission(r, "silence")
	id := r.Param("id")
	Require(IsID(id), "静默标识无效")
	status, _, err := alertmanagerHTTP("DELETE", "/api/v2/silence/"+url.PathEscape(id), nil)
	if err != nil {
		Fail(503, "alertmanager_unavailable", "Alertmanager 暂不可用，请确认服务已启动")
	}
	if status == 404 {
		Fail(404, "alertmanager_silence", "静默不存在或已过期")
	}
	if status < 200 || status >= 300 {
		Fail(503, "alertmanager_silence", fmt.Sprintf("Alertmanager 结束静默失败（HTTP %d）", status))
	}
	return nil
}

// ingestAlertmanager is the managed-webhook callback. Alertmanager posts its
// standard webhook payload here with the bearer token generated into the shared
// alertmanager secret directory; no operator-configured hook credential is
// needed. Gateway forwards /hooks/alert/* to this module over mTLS.
func ingestAlertmanager(r *Request) any {
	id := r.Query("source")
	r.Resource = id
	Require(IsID(id), "来源无效")
	token, err := readAlertmanagerToken()
	Require(err == nil, "Alertmanager 接入令牌未初始化")
	auth := r.R.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		Fail(401, "hook_auth", "来源认证失败")
	}
	given := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	a, b := sha256.Sum256([]byte(given)), sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare(a[:], b[:]) != 1 {
		Fail(401, "hook_auth", "来源认证失败")
	}
	source := r.Fetch("source", id, true)
	Permit(source.State != "disabled" && source.Data["provider"] == "alertmanager")
	return ingestPayload(r, source, parseIncoming(r))
}
