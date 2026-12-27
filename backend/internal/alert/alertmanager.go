package alert

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	yaml "go.yaml.in/yaml/v3"
)

// Managed Alertmanager control plane.
//
// T05 owns the routing/grouping/inhibition policy and writes Alertmanager's
// configuration file into the shared alertmanager secret directory, then asks
// the internal Alertmanager to reload. Alertmanager remains the notification
// grouping/silencing engine and posts its webhooks to the managed T05 callback.
// The generated receivers and bearer token are never edited by an operator.

const (
	amDefaultGroupWait      = 30
	amDefaultGroupInterval  = 300
	amDefaultRepeatInterval = 14400
	amDefaultResolveTimeout = 300
	amMaxGroupWait          = 3600
	amMaxGroupInterval      = 86400
	amMaxRepeatInterval     = 604800
	amMaxResolveTimeout     = 3600
	amMaxInhibitRules       = 50
	amMaxMatchersPerRule    = 8
	amMaxInhibitEqual       = 12
	amMaxSilenceMatchers    = 8
	amMaxSilenceDuration    = 31 * 24 * time.Hour
)

var amLabelRE = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,127}$`)

type AMMatcher struct {
	Name     string `json:"name"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
}
type AMInhibitRule struct {
	SourceMatchers []AMMatcher `json:"source_matchers"`
	TargetMatchers []AMMatcher `json:"target_matchers"`
	Equal          []string    `json:"equal"`
}
type AMSettings struct {
	Revision              int             `json:"revision"`
	GroupBy               []string        `json:"group_by"`
	GroupWaitSeconds      int             `json:"group_wait_seconds"`
	GroupIntervalSeconds  int             `json:"group_interval_seconds"`
	RepeatIntervalSeconds int             `json:"repeat_interval_seconds"`
	ResolveTimeoutSeconds int             `json:"resolve_timeout_seconds"`
	InhibitRules          []AMInhibitRule `json:"inhibit_rules"`
	ConfigHash            string          `json:"config_hash"`
	AppliedAt             *time.Time      `json:"applied_at"`
	ApplyError            string          `json:"apply_error"`
}

func defaultAlertmanagerSettings() AMSettings {
	return AMSettings{
		Revision: 1, GroupBy: []string{"alertname", "aiops_environment", "aiops_target_id"},
		GroupWaitSeconds: amDefaultGroupWait, GroupIntervalSeconds: amDefaultGroupInterval,
		RepeatIntervalSeconds: amDefaultRepeatInterval, ResolveTimeoutSeconds: amDefaultResolveTimeout,
		InhibitRules: []AMInhibitRule{},
	}
}

func normalizeAlertmanagerSettings(s *AMSettings) {
	if s.GroupBy == nil {
		s.GroupBy = []string{}
	}
	out := make([]string, 0, len(s.GroupBy))
	for _, name := range s.GroupBy {
		name = strings.TrimSpace(name)
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	s.GroupBy = out
	if s.InhibitRules == nil {
		s.InhibitRules = []AMInhibitRule{}
	}
	for i := range s.InhibitRules {
		rule := &s.InhibitRules[i]
		if rule.SourceMatchers == nil {
			rule.SourceMatchers = []AMMatcher{}
		}
		if rule.TargetMatchers == nil {
			rule.TargetMatchers = []AMMatcher{}
		}
		if rule.Equal == nil {
			rule.Equal = []string{}
		}
		eq := make([]string, 0, len(rule.Equal))
		for _, name := range rule.Equal {
			name = strings.TrimSpace(name)
			if name != "" && !slices.Contains(eq, name) {
				eq = append(eq, name)
			}
		}
		rule.Equal = eq
		for j := range rule.SourceMatchers {
			rule.SourceMatchers[j].Name = strings.TrimSpace(rule.SourceMatchers[j].Name)
			rule.SourceMatchers[j].Operator = strings.TrimSpace(rule.SourceMatchers[j].Operator)
		}
		for j := range rule.TargetMatchers {
			rule.TargetMatchers[j].Name = strings.TrimSpace(rule.TargetMatchers[j].Name)
			rule.TargetMatchers[j].Operator = strings.TrimSpace(rule.TargetMatchers[j].Operator)
		}
	}
}

func validateAMMatcher(m AMMatcher) string {
	if !amLabelRE.MatchString(m.Name) {
		return "抑制规则的标签名无效（需以字母或下划线开头，仅含字母、数字、下划线）"
	}
	if !OneOf(m.Operator, "=", "!=", "=~", "!~") {
		return "抑制规则的匹配符仅支持 =、!=、=~、!~"
	}
	if m.Value == "" || utf8.RuneCountInString(m.Value) > 256 {
		return "抑制规则的匹配值不能为空且不超过 256 个字符"
	}
	for _, ch := range m.Value {
		if ch < 0x20 || ch == 0x7f {
			return "抑制规则的匹配值不能包含控制字符"
		}
	}
	if m.Operator == "=~" || m.Operator == "!~" {
		if _, err := regexp.Compile(m.Value); err != nil {
			return "抑制规则的正则表达式无效"
		}
	}
	return ""
}

// validateAlertmanagerSettings is pure so it can be unit-tested and is reused
// for both API writes and the reconciler reading DB rows.
func validateAlertmanagerSettings(s AMSettings) string {
	if len(s.GroupBy) > 16 {
		return "分组标签最多 16 个"
	}
	for _, name := range s.GroupBy {
		if !amLabelRE.MatchString(name) {
			return "分组标签名无效（需以字母或下划线开头，仅含字母、数字、下划线）"
		}
	}
	if s.GroupWaitSeconds < 0 || s.GroupWaitSeconds > amMaxGroupWait {
		return fmt.Sprintf("分组等待必须在 0 到 %d 秒之间", amMaxGroupWait)
	}
	if s.GroupIntervalSeconds < 1 || s.GroupIntervalSeconds > amMaxGroupInterval {
		return fmt.Sprintf("分组间隔必须在 1 到 %d 秒之间", amMaxGroupInterval)
	}
	if s.RepeatIntervalSeconds < 60 || s.RepeatIntervalSeconds > amMaxRepeatInterval {
		return fmt.Sprintf("重复通知间隔必须在 60 到 %d 秒之间", amMaxRepeatInterval)
	}
	if s.ResolveTimeoutSeconds < 1 || s.ResolveTimeoutSeconds > amMaxResolveTimeout {
		return fmt.Sprintf("恢复超时必须为 1 到 %d 秒", amMaxResolveTimeout)
	}
	if len(s.InhibitRules) > amMaxInhibitRules {
		return fmt.Sprintf("抑制规则最多 %d 条", amMaxInhibitRules)
	}
	for i := range s.InhibitRules {
		rule := s.InhibitRules[i]
		if len(rule.SourceMatchers) < 1 || len(rule.SourceMatchers) > amMaxMatchersPerRule {
			return fmt.Sprintf("第 %d 条抑制规则的源告警匹配需为 1 到 %d 条", i+1, amMaxMatchersPerRule)
		}
		if len(rule.TargetMatchers) < 1 || len(rule.TargetMatchers) > amMaxMatchersPerRule {
			return fmt.Sprintf("第 %d 条抑制规则的被抑制告警匹配需为 1 到 %d 条", i+1, amMaxMatchersPerRule)
		}
		if len(rule.Equal) > amMaxInhibitEqual {
			return fmt.Sprintf("第 %d 条抑制规则的相同标签最多 %d 个", i+1, amMaxInhibitEqual)
		}
		for _, m := range rule.SourceMatchers {
			if msg := validateAMMatcher(m); msg != "" {
				return fmt.Sprintf("第 %d 条抑制规则（源）: %s", i+1, msg)
			}
		}
		for _, m := range rule.TargetMatchers {
			if msg := validateAMMatcher(m); msg != "" {
				return fmt.Sprintf("第 %d 条抑制规则（目标）: %s", i+1, msg)
			}
		}
		for _, name := range rule.Equal {
			if !amLabelRE.MatchString(name) {
				return fmt.Sprintf("第 %d 条抑制规则的相同标签名无效", i+1)
			}
		}
	}
	return ""
}

func amMatcherString(m AMMatcher) string {
	return m.Name + m.Operator + strconv.Quote(m.Value)
}
func amDuration(seconds int) string { return fmt.Sprintf("%ds", seconds) }

type amSource struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Environment string `json:"environment"`
	State       string `json:"state"`
	Receiver    string `json:"receiver"`
	RouteActive bool   `json:"route_active"`
}

func amReceiverName(sourceID string) string {
	return "aiops_t05_" + strings.ReplaceAll(sourceID, "-", "_")
}

// planAlertmanagerRoutes chooses one receiver per environment, preferring an
// active source over a test one. Two routable sources for the same environment
// are ambiguous at Alertmanager's label router, so only the first is generated
// and the duplicate is surfaced to the operator.
func planAlertmanagerRoutes(sources []amSource) (selected []amSource, duplicates []string, warnings []string) {
	ordered := slices.Clone(sources)
	sort.SliceStable(ordered, func(i, j int) bool {
		return amStatePriority(ordered[i].State) < amStatePriority(ordered[j].State)
	})
	seen := map[string]bool{}
	dup := map[string]bool{}
	for _, src := range ordered {
		if src.State != "active" && src.State != "test" {
			continue
		}
		env := strings.TrimSpace(src.Environment)
		if env == "" {
			warnings = append(warnings, fmt.Sprintf("来源「%s」未设置环境，无法生成 Alertmanager 路由", src.Name))
			continue
		}
		if seen[env] {
			if !dup[env] {
				duplicates = append(duplicates, env)
				dup[env] = true
			}
			continue
		}
		seen[env] = true
		src.Environment = env
		src.Receiver = amReceiverName(src.ID)
		src.RouteActive = true
		selected = append(selected, src)
	}
	return selected, duplicates, warnings
}
func amStatePriority(state string) int {
	switch state {
	case "active":
		return 0
	case "test":
		return 1
	default:
		return 2
	}
}

type amConfigFile struct {
	Global       amGlobal     `yaml:"global"`
	Route        amRoute      `yaml:"route"`
	Receivers    []amReceiver `yaml:"receivers"`
	InhibitRules []amInhibit  `yaml:"inhibit_rules,omitempty"`
}
type amGlobal struct {
	ResolveTimeout string `yaml:"resolve_timeout"`
}
type amRoute struct {
	Receiver       string         `yaml:"receiver"`
	GroupBy        []string       `yaml:"group_by"`
	GroupWait      string         `yaml:"group_wait"`
	GroupInterval  string         `yaml:"group_interval"`
	RepeatInterval string         `yaml:"repeat_interval"`
	Routes         []amChildRoute `yaml:"routes,omitempty"`
}
type amChildRoute struct {
	Matchers []string `yaml:"matchers"`
	Receiver string   `yaml:"receiver"`
	Continue bool     `yaml:"continue,omitempty"`
}
type amReceiver struct {
	Name           string      `yaml:"name"`
	WebhookConfigs []amWebhook `yaml:"webhook_configs,omitempty"`
}
type amWebhook struct {
	URL          string       `yaml:"url"`
	SendResolved bool         `yaml:"send_resolved"`
	MaxAlerts    int          `yaml:"max_alerts,omitempty"`
	HTTPConfig   amHTTPConfig `yaml:"http_config,omitempty"`
}
type amHTTPConfig struct {
	Authorization amAuthorization `yaml:"authorization"`
}
type amAuthorization struct {
	Type        string `yaml:"type"`
	Credentials string `yaml:"credentials"`
}
type amInhibit struct {
	SourceMatchers []string `yaml:"source_matchers"`
	TargetMatchers []string `yaml:"target_matchers"`
	Equal          []string `yaml:"equal,omitempty"`
}

func buildAlertmanagerConfig(settings AMSettings, sources []amSource, token, webhookBase string) ([]byte, error) {
	normalizeAlertmanagerSettings(&settings)
	if msg := validateAlertmanagerSettings(settings); msg != "" {
		return nil, errors.New(msg)
	}
	if len(token) < 24 {
		return nil, errors.New("Alertmanager 接入令牌未初始化")
	}
	base, err := url.Parse(webhookBase)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("Alertmanager 回调地址配置无效")
	}
	selected, _, _ := planAlertmanagerRoutes(sources)
	receivers := []amReceiver{{Name: "aiops_null"}}
	route := amRoute{
		Receiver: "aiops_null", GroupBy: settings.GroupBy,
		GroupWait: amDuration(settings.GroupWaitSeconds), GroupInterval: amDuration(settings.GroupIntervalSeconds),
		RepeatInterval: amDuration(settings.RepeatIntervalSeconds),
	}
	for _, src := range selected {
		name := amReceiverName(src.ID)
		url := strings.TrimRight(webhookBase, "/") + "?source=" + url.QueryEscape(src.ID)
		receivers = append(receivers, amReceiver{Name: name, WebhookConfigs: []amWebhook{{
			URL: url, SendResolved: true, MaxAlerts: 100,
			HTTPConfig: amHTTPConfig{Authorization: amAuthorization{Type: "Bearer", Credentials: token}},
		}}})
		route.Routes = append(route.Routes, amChildRoute{Matchers: []string{"aiops_environment=" + strconv.Quote(src.Environment)}, Receiver: name})
	}
	cfg := amConfigFile{
		Global: amGlobal{ResolveTimeout: amDuration(settings.ResolveTimeoutSeconds)},
		Route:  route, Receivers: receivers,
	}
	for _, rule := range settings.InhibitRules {
		ir := amInhibit{}
		for _, m := range rule.SourceMatchers {
			ir.SourceMatchers = append(ir.SourceMatchers, amMatcherString(m))
		}
		for _, m := range rule.TargetMatchers {
			ir.TargetMatchers = append(ir.TargetMatchers, amMatcherString(m))
		}
		ir.Equal = slices.Clone(rule.Equal)
		cfg.InhibitRules = append(cfg.InhibitRules, ir)
	}
	body, err := yaml.Marshal(&cfg)
	if err != nil {
		return nil, fmt.Errorf("生成 Alertmanager 配置失败: %w", err)
	}
	return body, nil
}

// --------------------------------------------------------------- env/config --

func alertmanagerBaseURL() string {
	if v := strings.TrimSpace(os.Getenv("AIOPS_ALERTMANAGER_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "http://alertmanager:9093"
}
func alertmanagerConfigPath() string {
	if v := strings.TrimSpace(os.Getenv("AIOPS_ALERTMANAGER_CONFIG")); v != "" {
		return v
	}
	return "/etc/alertmanager/config/alertmanager.yml"
}
func alertmanagerTokenFile() string {
	if v := strings.TrimSpace(os.Getenv("AIOPS_ALERTMANAGER_TOKEN_FILE")); v != "" {
		return v
	}
	return "/etc/alertmanager/webhook-token"
}
func alertmanagerWebhookBase() string {
	if v := strings.TrimSpace(os.Getenv("AIOPS_ALERTMANAGER_WEBHOOK_BASE")); v != "" {
		return v
	}
	return "http://gateway/hooks/alert/alertmanager"
}
func alertmanagerPublicPort() string {
	v := strings.TrimSpace(os.Getenv("AIOPS_ALERTMANAGER_PORT"))
	if v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n < 65536 {
			return v
		}
	}
	return "10404"
}
func readAlertmanagerToken() (string, error) {
	raw, err := os.ReadFile(alertmanagerTokenFile())
	if err != nil {
		return "", errors.New("Alertmanager 接入令牌未初始化")
	}
	token := strings.TrimSpace(string(raw))
	if len(token) < 24 {
		return "", errors.New("Alertmanager 接入令牌无效")
	}
	return token, nil
}

func loadAlertmanagerSettings(r *Request) AMSettings {
	s := defaultAlertmanagerSettings()
	row := r.One("SELECT * FROM alertmanager_settings WHERE id=true")
	s.Revision = intField(row, "revision", 1)
	if raw, ok := row["group_by"]; ok && raw != nil {
		s.GroupBy = As[[]string](raw)
	}
	s.GroupWaitSeconds = intField(row, "group_wait_seconds", amDefaultGroupWait)
	s.GroupIntervalSeconds = intField(row, "group_interval_seconds", amDefaultGroupInterval)
	s.RepeatIntervalSeconds = intField(row, "repeat_interval_seconds", amDefaultRepeatInterval)
	s.ResolveTimeoutSeconds = intField(row, "resolve_timeout_seconds", amDefaultResolveTimeout)
	if raw, ok := row["inhibit_rules"]; ok && raw != nil {
		s.InhibitRules = As[[]AMInhibitRule](raw)
	}
	s.ConfigHash = Str(row, "config_hash")
	s.ApplyError = Str(row, "apply_error")
	if stamp, ok := row["applied_at"].(time.Time); ok {
		t := stamp
		s.AppliedAt = &t
	}
	normalizeAlertmanagerSettings(&s)
	return s
}

func loadAlertmanagerSources(r *Request) []amSource {
	rows := r.Rows(`SELECT id,name,state,data->>'environment' AS environment FROM records
  WHERE kind='source' AND deleted_at IS NULL AND data->>'provider'='alertmanager' ORDER BY created_at,id`)
	out := make([]amSource, 0, len(rows))
	for _, row := range rows {
		out = append(out, amSource{ID: Str(row, "id"), Name: Str(row, "name"), Environment: Str(row, "environment"), State: Str(row, "state")})
	}
	return out
}

func desiredAlertmanagerConfig(r *Request) (content []byte, hash string, err error) {
	settings := loadAlertmanagerSettings(r)
	if msg := validateAlertmanagerSettings(settings); msg != "" {
		return nil, "", errors.New(msg)
	}
	token, err := readAlertmanagerToken()
	if err != nil {
		return nil, "", err
	}
	content, err = buildAlertmanagerConfig(settings, loadAlertmanagerSources(r), token, alertmanagerWebhookBase())
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(content)
	return content, fmt.Sprintf("%x", sum[:]), nil
}

func writeAlertmanagerConfig(content []byte) error {
	path := alertmanagerConfigPath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return errors.New("Alertmanager 配置目录不可写")
	}
	tmp, err := os.CreateTemp(dir, ".alertmanager-*.tmp")
	if err != nil {
		return errors.New("Alertmanager 配置目录不可写")
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil && !isWindows() {
		_ = tmp.Close()
		return errors.New("无法设置 Alertmanager 配置权限")
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return errors.New("写入 Alertmanager 配置失败")
	}
	if err := tmp.Close(); err != nil {
		return errors.New("写入 Alertmanager 配置失败")
	}
	if err := os.Rename(tmpName, path); err != nil {
		return errors.New("替换 Alertmanager 配置失败")
	}
	return nil
}

func isWindows() bool { return os.PathSeparator == '\\' }

func reloadAlertmanager() error {
	status, body, err := alertmanagerHTTP("POST", "/-/reload", nil)
	if err != nil {
		return errors.New("无法连接 Alertmanager，请确认服务已启动")
	}
	if status < 200 || status >= 300 {
		detail := strings.TrimSpace(string(body))
		if len(detail) > 180 {
			detail = detail[:180]
		}
		if detail == "" {
			return fmt.Errorf("Alertmanager 热加载失败（HTTP %d）", status)
		}
		return fmt.Errorf("Alertmanager 热加载失败（HTTP %d）: %s", status, detail)
	}
	return nil
}

func applyAlertmanagerConfig(r *Request) error {
	content, hash, err := desiredAlertmanagerConfig(r)
	if err != nil {
		return err
	}
	if err := writeAlertmanagerConfig(content); err != nil {
		return err
	}
	if err := reloadAlertmanager(); err != nil {
		return err
	}
	r.Exec("UPDATE alertmanager_settings SET config_hash=$1,applied_at=clock_timestamp(),apply_error='' WHERE id=true", hash)
	return nil
}

func reconcileAlertmanager(r *Request) error {
	content, hash, err := desiredAlertmanagerConfig(r)
	if err != nil {
		return err
	}
	settings := loadAlertmanagerSettings(r)
	current, _ := os.ReadFile(alertmanagerConfigPath())
	if settings.ConfigHash == hash && Digest(current) == hash {
		return nil
	}
	if err := writeAlertmanagerConfig(content); err != nil {
		return err
	}
	if err := reloadAlertmanager(); err != nil {
		return err
	}
	r.Exec("UPDATE alertmanager_settings SET config_hash=$1,applied_at=clock_timestamp(),apply_error='' WHERE id=true", hash)
	return nil
}

func alertmanagerLoop(s *Server) {
	for s.Context().Err() == nil {
		select {
		case <-s.Context().Done():
			return
		case <-time.After(5 * time.Second):
		}
		Background(func() {
			r := s.Background()
			if !s.Config.Ready(r) {
				return
			}
			if err := reconcileAlertmanager(r); err != nil {
				msg := err.Error()
				if len(msg) > 300 {
					msg = msg[:300]
				}
				r.Exec("UPDATE alertmanager_settings SET apply_error=$1 WHERE id=true", msg)
			}
		})
	}
}

// alertmanagerHTTP performs an internal managed-Alertmanager API call. The
// base URL comes only from deployment env, never from user input.
func alertmanagerHTTP(method, path string, payload any) (int, []byte, error) {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(raw)
	} else {
		body = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, alertmanagerBaseURL()+path, body)
	if err != nil {
		return 0, nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 8 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	return res.StatusCode, raw, err
}
