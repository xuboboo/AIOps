package alert

import (
	"strings"
	"testing"
	"time"

	yaml "go.yaml.in/yaml/v3"
)

func testSettings() AMSettings {
	s := defaultAlertmanagerSettings()
	s.InhibitRules = []AMInhibitRule{{
		SourceMatchers: []AMMatcher{{Name: "severity", Operator: "=", Value: "critical"}},
		TargetMatchers: []AMMatcher{{Name: "severity", Operator: "=~", Value: "warning|info"}},
		Equal:          []string{"alertname", "aiops_environment", "aiops_target_id"},
	}}
	return s
}

func TestBuildAlertmanagerConfigRoutesGroupingAndInhibition(t *testing.T) {
	src := []amSource{
		{ID: "11111111-1111-4111-8111-111111111111", Name: "生产", Environment: "生产", State: "active"},
		{ID: "22222222-2222-4222-8222-222222222222", Name: "生产备用", Environment: "生产", State: "active"},
		{ID: "33333333-3333-4333-8333-333333333333", Name: "测试", Environment: "测试", State: "test"},
		{ID: "44444444-4444-4444-8444-444444444444", Name: "停用", Environment: "预发", State: "disabled"},
	}
	token := strings.Repeat("k", 48)
	body, err := buildAlertmanagerConfig(testSettings(), src, token, "http://gateway/hooks/alert/alertmanager")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(body, &doc); err != nil {
		t.Fatalf("yaml: %v\n%s", err, body)
	}
	route := doc["route"].(map[string]any)
	if route["receiver"] != "aiops_null" {
		t.Fatalf("default receiver = %v", route["receiver"])
	}
	groupBy := route["group_by"].([]any)
	if len(groupBy) != 3 || groupBy[0] != "alertname" || groupBy[2] != "aiops_target_id" {
		t.Fatalf("group_by = %#v", groupBy)
	}
	if route["group_wait"] != "30s" || route["group_interval"] != "300s" || route["repeat_interval"] != "14400s" {
		t.Fatalf("route durations: %v / %v / %v", route["group_wait"], route["group_interval"], route["repeat_interval"])
	}
	routes := route["routes"].([]any)
	if len(routes) != 2 {
		t.Fatalf("child routes = %d, want 2: %s", len(routes), body)
	}
	first := routes[0].(map[string]any)
	if first["receiver"] != "aiops_t05_11111111_1111_4111_8111_111111111111" {
		t.Fatalf("first receiver = %v (active source should win the duplicate environment)", first["receiver"])
	}
	matcher := first["matchers"].([]any)[0].(string)
	if matcher != `aiops_environment="生产"` {
		t.Fatalf("matcher = %q", matcher)
	}
	if strings.Contains(string(body), "44444444") {
		t.Fatalf("disabled source must not be routed/received")
	}
	receivers := doc["receivers"].([]any)
	if len(receivers) != 3 { // null + one per selected active/test source
		t.Fatalf("receivers = %d, want 3", len(receivers))
	}
	prod := receivers[1].(map[string]any)
	webhooks := prod["webhook_configs"].([]any)
	webhook := webhooks[0].(map[string]any)
	if webhook["url"] != "http://gateway/hooks/alert/alertmanager?source=11111111-1111-4111-8111-111111111111" || webhook["send_resolved"] != true {
		t.Fatalf("webhook = %#v", webhook)
	}
	auth := webhook["http_config"].(map[string]any)["authorization"].(map[string]any)
	if auth["type"] != "Bearer" || auth["credentials"] != token {
		t.Fatalf("authorization config did not carry the managed token")
	}
	inhibit := doc["inhibit_rules"].([]any)[0].(map[string]any)
	srcMatchers := inhibit["source_matchers"].([]any)
	if len(srcMatchers) != 1 || srcMatchers[0] != `severity="critical"` {
		t.Fatalf("source matchers = %#v", srcMatchers)
	}
	tgt := inhibit["target_matchers"].([]any)[0].(string)
	if tgt != `severity=~"warning|info"` {
		t.Fatalf("target matcher = %q", tgt)
	}
	eq := inhibit["equal"].([]any)
	if len(eq) != 3 {
		t.Fatalf("equal = %#v", eq)
	}
	_, dups, _ := planAlertmanagerRoutes(src)
	if len(dups) != 1 || dups[0] != "生产" {
		t.Fatalf("duplicates = %v", dups)
	}
}

func TestBuildAlertmanagerConfigWithNoSourcesStillValid(t *testing.T) {
	s := defaultAlertmanagerSettings()
	s.GroupBy = []string{}
	s.InhibitRules = []AMInhibitRule{}
	body, err := buildAlertmanagerConfig(s, nil, strings.Repeat("x", 32), "http://gateway/hooks/alert/alertmanager")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(body, &doc); err != nil {
		t.Fatalf("yaml: %v\n%s", err, body)
	}
	if _, ok := doc["inhibit_rules"]; ok {
		t.Fatal("empty inhibit rules should be omitted")
	}
	route := doc["route"].(map[string]any)
	if len(route["group_by"].([]any)) != 0 {
		t.Fatalf("empty group_by should be explicit [] for Alertmanager group-all semantics: %v", route["group_by"])
	}
	if _, ok := route["routes"]; ok {
		t.Fatalf("no routes expected without alertmanager sources: %v", route["routes"])
	}
	if len(doc["receivers"].([]any)) != 1 {
		t.Fatalf("only aiops_null receiver expected")
	}
}

func TestAlertmanagerSettingsValidation(t *testing.T) {
	if msg := validateAlertmanagerSettings(defaultAlertmanagerSettings()); msg != "" {
		t.Fatalf("default settings invalid: %s", msg)
	}
	cases := []struct {
		name string
		edit func(*AMSettings)
	}{
		{"bad group label", func(s *AMSettings) { s.GroupBy = []string{"bad-label"} }},
		{"group wait too large", func(s *AMSettings) { s.GroupWaitSeconds = 3601 }},
		{"group interval zero", func(s *AMSettings) { s.GroupIntervalSeconds = 0 }},
		{"repeat too short", func(s *AMSettings) { s.RepeatIntervalSeconds = 59 }},
		{"resolve zero", func(s *AMSettings) { s.ResolveTimeoutSeconds = 0 }},
		{"empty inhibit source", func(s *AMSettings) {
			s.InhibitRules = []AMInhibitRule{{TargetMatchers: []AMMatcher{{Name: "severity", Operator: "=", Value: "warning"}}}}
		}},
		{"bad operator", func(s *AMSettings) {
			s.InhibitRules = []AMInhibitRule{{SourceMatchers: []AMMatcher{{Name: "severity", Operator: "==", Value: "critical"}},
				TargetMatchers: []AMMatcher{{Name: "severity", Operator: "=", Value: "warning"}}}}
		}},
		{"bad regex", func(s *AMSettings) {
			s.InhibitRules = []AMInhibitRule{{SourceMatchers: []AMMatcher{{Name: "severity", Operator: "=~", Value: "["}},
				TargetMatchers: []AMMatcher{{Name: "severity", Operator: "=", Value: "warning"}}}}
		}},
		{"control in value", func(s *AMSettings) {
			s.InhibitRules = []AMInhibitRule{{SourceMatchers: []AMMatcher{{Name: "severity", Operator: "=", Value: "a\nb"}},
				TargetMatchers: []AMMatcher{{Name: "severity", Operator: "=", Value: "warning"}}}}
		}},
		{"bad equal label", func(s *AMSettings) {
			s.InhibitRules = []AMInhibitRule{{SourceMatchers: []AMMatcher{{Name: "severity", Operator: "=", Value: "critical"}},
				TargetMatchers: []AMMatcher{{Name: "severity", Operator: "=", Value: "warning"}}, Equal: []string{"bad label"}}}
		}},
	}
	for _, tc := range cases {
		s := defaultAlertmanagerSettings()
		tc.edit(&s)
		if msg := validateAlertmanagerSettings(s); msg == "" {
			t.Errorf("%s: expected validation failure", tc.name)
		}
	}
	// normalize trims and deduplicates group labels / equal labels.
	s := defaultAlertmanagerSettings()
	s.GroupBy = []string{" alertname ", "alertname", "", "target_id"}
	s.InhibitRules = []AMInhibitRule{{
		SourceMatchers: []AMMatcher{{Name: " severity ", Operator: " = ", Value: "critical"}},
		TargetMatchers: []AMMatcher{{Name: "severity", Operator: "=", Value: "warning"}},
		Equal:          []string{" alertname ", "alertname", ""},
	}}
	normalizeAlertmanagerSettings(&s)
	if len(s.GroupBy) != 2 || s.GroupBy[0] != "alertname" {
		t.Fatalf("normalized group_by = %#v", s.GroupBy)
	}
	if len(s.InhibitRules[0].Equal) != 1 || s.InhibitRules[0].SourceMatchers[0].Name != "severity" || s.InhibitRules[0].SourceMatchers[0].Operator != "=" {
		t.Fatalf("normalized rule = %#v", s.InhibitRules[0])
	}
}

func TestSilenceRequestValidation(t *testing.T) {
	now := time.Now().UTC()
	good := amSilenceRequest{
		Matchers: []amSilenceInputMatcher{{Name: "alertname", Operator: "=", Value: "DiskFull"}, {Name: "aiops_environment", Operator: "=~", Value: "生产|预发"}},
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour), Comment: "计划维护",
	}
	start, end, comment, msg := validateSilenceRequest(good)
	if msg != "" || comment != "计划维护" || start.Before(now.Add(-time.Second)) || !end.After(start) {
		t.Fatalf("good silence rejected: %q %v %v", msg, start, end)
	}
	if start.After(now.Add(time.Second)) { // a past start is clamped to now
		t.Fatalf("past start was not clamped: %v", start)
	}
	cases := []struct {
		name string
		edit func(*amSilenceRequest)
	}{
		{"no matchers", func(r *amSilenceRequest) { r.Matchers = nil }},
		{"bad label", func(r *amSilenceRequest) { r.Matchers[0].Name = "bad label" }},
		{"bad operator", func(r *amSilenceRequest) { r.Matchers[0].Operator = "==" }},
		{"bad regex", func(r *amSilenceRequest) { r.Matchers[1].Value = "[" }},
		{"empty comment", func(r *amSilenceRequest) { r.Comment = "  " }},
		{"end before start", func(r *amSilenceRequest) { r.EndsAt = r.StartsAt.Add(-time.Minute) }},
		{"too long", func(r *amSilenceRequest) { r.EndsAt = now.Add(32 * 24 * time.Hour) }},
		{"expired", func(r *amSilenceRequest) { r.StartsAt = now.Add(-2 * time.Hour); r.EndsAt = now.Add(-time.Hour) }},
	}
	for _, tc := range cases {
		in := good
		in.Matchers = append([]amSilenceInputMatcher(nil), good.Matchers...)
		tc.edit(&in)
		if _, _, _, msg := validateSilenceRequest(in); msg == "" {
			t.Errorf("%s: expected validation failure", tc.name)
		}
	}
}
