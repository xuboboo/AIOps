package aiops

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/xuboboo/AIOps/backend/internal/aiops/analysis"
	module "github.com/xuboboo/AIOps/backend/pkg/module"
	"github.com/xuboboo/AIOps/backend/pkg/platformv1"
	web "github.com/xuboboo/AIOps/backend/pkg/web"
)

func TestParseAdviceMinutes(t *testing.T) {
	cases := []struct {
		raw    string
		want   int
		wantOK bool
	}{
		{"", 60, true},
		{"1", 1, true},
		{"60", 60, true},
		{"240", 240, true},
		{"0", 0, false},
		{"241", 0, false},
		{"-1", 0, false},
		{"abc", 0, false},
		{"60.5", 0, false},
		{"999999999999999999999999", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseAdviceMinutes(tc.raw)
		if got != tc.want || ok != tc.wantOK {
			t.Errorf("parseAdviceMinutes(%q) = (%d, %v), want (%d, %v)", tc.raw, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestAdviceStatus(t *testing.T) {
	metric := analysis.Evidence{Source: "T02", Kind: "metric", Target: "target-1"}
	cause := analysis.Candidate{Target: "target-1", Cause: "aiops_cpu_percent"}
	succeeded := analysis.Evidence{Source: "T03", Kind: "job", State: "succeeded", Target: "target-1"}
	failed := analysis.Evidence{Source: "T03", Kind: "job", State: "failed", Target: "target-1"}
	cases := []struct {
		name       string
		mode       string
		facts      []analysis.Evidence
		causes     []analysis.Candidate
		queries    int
		maxQueries int
		ctxErr     error
		want       string
	}{
		{"rule baseline with exactly one cause", "alert", []analysis.Evidence{metric}, []analysis.Candidate{cause}, 1, 4, nil, "baseline"},
		{"no causes is insufficient", "alert", []analysis.Evidence{metric}, nil, 1, 4, nil, "insufficient"},
		{"no facts is insufficient", "alert", nil, nil, 0, 4, nil, "insufficient"},
		{"query budget wins over insufficient", "alert", []analysis.Evidence{metric}, nil, 4, 4, nil, "degraded"},
		{"query budget overrun is degraded", "alert", []analysis.Evidence{metric}, []analysis.Candidate{cause}, 5, 4, nil, "degraded"},
		{"timeout wins over insufficient", "alert", nil, nil, 0, 4, context.DeadlineExceeded, "degraded"},
		{"cancel degrades even with a cause", "alert", []analysis.Evidence{metric}, []analysis.Candidate{cause}, 1, 4, context.Canceled, "degraded"},
		{"single succeeded job has no cause and stays baseline", "job", []analysis.Evidence{succeeded}, nil, 1, 4, nil, "baseline"},
		{"single failed job is insufficient", "job", []analysis.Evidence{failed}, nil, 1, 4, nil, "insufficient"},
		{"succeeded job with another fact is insufficient", "job", []analysis.Evidence{succeeded, metric}, nil, 1, 4, nil, "insufficient"},
		{"alert mode does not exempt a succeeded job", "alert", []analysis.Evidence{succeeded}, nil, 1, 4, nil, "insufficient"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := adviceStatus(tc.mode, tc.facts, tc.causes, tc.queries, tc.maxQueries, tc.ctxErr)
			if got != tc.want {
				t.Fatalf("adviceStatus() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBuildAdviceResponseFieldsAndLimits(t *testing.T) {
	zone := time.FixedZone("UTC+8", 8*60*60)
	cutoff := time.Date(2026, 12, 27, 20, 34, 56, 789000000, zone)
	start := cutoff.Add(-60 * time.Minute)
	generatedAt := cutoff.Add(4 * time.Second)

	facts := make([]analysis.Evidence, 0, 85)
	for i := 0; i < 85; i++ {
		facts = append(facts, analysis.Evidence{
			ID: fmt.Sprintf("E%d", i+1), Source: "T02", Kind: "metric", Ref: fmt.Sprintf("ref-%d", i+1),
			Target: "target-1", Alias: "R1", Metric: "aiops_cpu_percent", Occurred: start.Add(time.Duration(i) * time.Second), Available: start,
		})
	}
	causes := make([]analysis.Candidate, 0, 10)
	for i := 0; i < 10; i++ {
		causes = append(causes, analysis.Candidate{
			Target: "target-1", Alias: "R1", Cause: fmt.Sprintf("rank-%02d", i), Score: 100 - i,
			Supports: []string{fmt.Sprintf("E%d", i+1)}, Against: []string{}, Missing: []string{}, Check: "核对原始趋势",
		})
	}
	run := &investigation{
		mode: "alert", start: start, end: cutoff, facts: facts, queries: 7,
		policy:  Policy{MaxQueries: 12},
		missing: []string{"缺口一", "缺口二"},
		scope: Scope{
			Incident: "incident-1", Episode: "episode-1", Environment: "生产", Minutes: 60,
			Targets: []ItemScope{{ID: "target-1", Kind: "server", Revision: 3}},
		},
	}

	got := buildAdviceResponse(run, "group-1", causes, nil, generatedAt)
	if got.IncidentID != "incident-1" || got.EpisodeID != "episode-1" || got.GroupID != "group-1" ||
		got.TargetID != "target-1" || got.Environment != "生产" || got.Mode != "alert" ||
		got.Status != "baseline" || got.Queries != 7 {
		t.Fatalf("unexpected identity/status fields: %+v", got)
	}
	if got.Window.Minutes != 60 || got.Window.Cutoff != "2026-12-27T12:34:56.789Z" ||
		got.Window.From != "2026-12-27T11:34:56.789Z" || got.GeneratedAt != "2026-12-27T12:35:00.789Z" {
		t.Fatalf("unexpected window/timestamps: %+v generated_at=%q", got.Window, got.GeneratedAt)
	}
	windowCutoff, err := time.Parse(time.RFC3339Nano, got.Window.Cutoff)
	if err != nil || windowCutoff != cutoff.UTC() {
		t.Fatalf("window cutoff lost precision: %q (err=%v)", got.Window.Cutoff, err)
	}
	windowFrom, err := time.Parse(time.RFC3339Nano, got.Window.From)
	if err != nil || windowFrom != start.UTC() || windowCutoff.Sub(windowFrom) != 60*time.Minute {
		t.Fatalf("window from mismatch: %q (err=%v)", got.Window.From, err)
	}
	if len(got.Evidence) != maxAdviceEvidence || got.Evidence[0].ID != "E1" || got.Evidence[79].ID != "E80" {
		t.Fatalf("evidence was not capped as a stable prefix: len=%d", len(got.Evidence))
	}
	if len(got.Causes) != maxAdviceCauses {
		t.Fatalf("causes len=%d, want %d", len(got.Causes), maxAdviceCauses)
	}
	for i, c := range got.Causes {
		if c.Cause != fmt.Sprintf("rank-%02d", i) || c.Score != 100-i || c.Target != "target-1" {
			t.Fatalf("cause rank order changed at %d: %+v", i, c)
		}
	}
	if !slices.Equal(got.Gaps, []string{"缺口一", "缺口二"}) {
		t.Fatalf("unexpected gaps: %v", got.Gaps)
	}

	run.missing[0] = "changed"
	if got.Gaps[0] != "缺口一" {
		t.Fatal("response gaps alias the investigation slice")
	}

	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	wantKeys := []string{"incident_id", "episode_id", "group_id", "target_id", "environment", "mode", "status", "window", "evidence", "causes", "gaps", "queries", "generated_at"}
	gotKeys := make([]string, 0, len(top))
	for k := range top {
		gotKeys = append(gotKeys, k)
	}
	sort.Strings(wantKeys)
	sort.Strings(gotKeys)
	if !slices.Equal(gotKeys, wantKeys) {
		t.Fatalf("response keys = %v, want %v", gotKeys, wantKeys)
	}
	var window map[string]json.RawMessage
	if err := json.Unmarshal(top["window"], &window); err != nil {
		t.Fatal(err)
	}
	wantWindowKeys := []string{"cutoff", "from", "minutes"}
	gotWindowKeys := make([]string, 0, len(window))
	for k := range window {
		gotWindowKeys = append(gotWindowKeys, k)
	}
	sort.Strings(gotWindowKeys)
	if !slices.Equal(gotWindowKeys, wantWindowKeys) {
		t.Fatalf("window keys = %v, want %v", gotWindowKeys, wantWindowKeys)
	}
	var evidence []analysis.Evidence
	if err := json.Unmarshal(top["evidence"], &evidence); err != nil || len(evidence) != maxAdviceEvidence {
		t.Fatalf("evidence JSON type/limit mismatch: len=%d err=%v", len(evidence), err)
	}
	var ranked []analysis.Candidate
	if err := json.Unmarshal(top["causes"], &ranked); err != nil || len(ranked) != maxAdviceCauses {
		t.Fatalf("causes JSON type/limit mismatch: len=%d err=%v", len(ranked), err)
	}
}

func TestBuildAdviceResponseEmptyArraysAndDegraded(t *testing.T) {
	cutoff := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	run := &investigation{
		mode: "alert", start: cutoff.Add(-60 * time.Minute), end: cutoff,
		policy: Policy{MaxQueries: 4},
		scope: Scope{
			Incident: "incident-1", Episode: "episode-1", Environment: "生产", Minutes: 60,
			Targets: []ItemScope{{ID: "target-1"}},
		},
	}

	insufficient := buildAdviceResponse(run, "group-1", nil, nil, cutoff)
	if insufficient.Status != "insufficient" {
		t.Fatalf("status = %q, want insufficient", insufficient.Status)
	}
	if insufficient.Evidence == nil || insufficient.Causes == nil || insufficient.Gaps == nil {
		t.Fatalf("empty response slices must be non-nil: %+v", insufficient)
	}
	raw := string(web.JSON(insufficient))
	for _, field := range []string{`"evidence":[]`, `"causes":[]`, `"gaps":[]`} {
		if !strings.Contains(raw, field) {
			t.Errorf("empty response JSON missing %s: %s", field, raw)
		}
	}

	run.queries = run.policy.MaxQueries
	budget := buildAdviceResponse(run, "group-1", nil, nil, cutoff)
	if budget.Status != "degraded" || budget.Queries != run.policy.MaxQueries {
		t.Fatalf("budget status=%q queries=%d, want degraded/%d", budget.Status, budget.Queries, run.policy.MaxQueries)
	}

	run.queries = 1
	causes := []analysis.Candidate{{Target: "target-1", Cause: "aiops_cpu_percent"}}
	timedOut := buildAdviceResponse(run, "group-1", causes, context.DeadlineExceeded, cutoff)
	if timedOut.Status != "degraded" {
		t.Fatalf("timeout status=%q, want degraded", timedOut.Status)
	}
}

func TestAdviceAuthAndParameterValidation(t *testing.T) {
	group := "11111111-1111-4111-8111-111111111111"
	otherGroup := "55555555-5555-4555-8555-555555555555"
	subject := "44444444-4444-4444-8444-444444444444"
	incident := "22222222-2222-4222-8222-222222222222"
	episode := "33333333-3333-4333-8333-333333333333"
	base := []string{"group_id", group, "incident_id", incident, "episode_id", episode}

	t.Run("missing group is forbidden before any platform call", func(t *testing.T) {
		calls := 0
		transport := adviceTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			return adviceJSONResponse(req, `{"allow":true}`), nil
		})
		r := adviceTestRequest(t, adviceQuery("incident_id", incident, "episode_id", episode), platformv1.Identity{Subject: subject, Groups: []string{group}}, transport)
		p := expectAdviceProblem(t, r)
		if p.Status != http.StatusForbidden || p.Code != "forbidden" || calls != 0 {
			t.Fatalf("problem=%+v calls=%d", p, calls)
		}
	})
	t.Run("ungranted or malformed group is forbidden before any platform call", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			group    string
			identity []string
		}{
			{"ungranted", group, []string{otherGroup}},
			{"malformed", "not-a-uuid", []string{"not-a-uuid"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				calls := 0
				transport := adviceTripFunc(func(req *http.Request) (*http.Response, error) {
					calls++
					return adviceJSONResponse(req, `{"allow":true}`), nil
				})
				r := adviceTestRequest(t, adviceQuery("group_id", tc.group, "incident_id", incident, "episode_id", episode), platformv1.Identity{Subject: subject, Groups: tc.identity}, transport)
				p := expectAdviceProblem(t, r)
				if p.Status != http.StatusForbidden || p.Code != "forbidden" || calls != 0 {
					t.Fatalf("problem=%+v calls=%d", p, calls)
				}
			})
		}
	})
	t.Run("platform denial is forbidden", func(t *testing.T) {
		calls := 0
		transport := adviceDecisionTransport(t, subject, group, false, &calls)
		r := adviceTestRequest(t, adviceQuery(base...), platformv1.Identity{Subject: subject, Groups: []string{group}}, transport)
		p := expectAdviceProblem(t, r)
		if p.Status != http.StatusForbidden || p.Code != "forbidden" || calls != 1 {
			t.Fatalf("problem=%+v calls=%d", p, calls)
		}
	})

	t.Run("invalid identifiers and minutes are rejected before policy access", func(t *testing.T) {
		cases := []struct {
			name  string
			query string
		}{
			{"missing incident", adviceQuery("group_id", group, "episode_id", episode)},
			{"malformed incident", adviceQuery("group_id", group, "incident_id", "bad", "episode_id", episode)},
			{"missing episode", adviceQuery("group_id", group, "incident_id", incident)},
			{"malformed episode", adviceQuery("group_id", group, "incident_id", incident, "episode_id", "bad")},
			{"zero minutes", adviceQuery(append(slices.Clone(base), "minutes", "0")...)},
			{"too many minutes", adviceQuery(append(slices.Clone(base), "minutes", "241")...)},
			{"negative minutes", adviceQuery(append(slices.Clone(base), "minutes", "-1")...)},
			{"non-numeric minutes", adviceQuery(append(slices.Clone(base), "minutes", "abc")...)},
			{"fractional minutes", adviceQuery(append(slices.Clone(base), "minutes", "60.5")...)},
			{"overflowing minutes", adviceQuery(append(slices.Clone(base), "minutes", "999999999999999999999999")...)},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				calls := 0
				transport := adviceDecisionTransport(t, subject, group, true, &calls)
				r := adviceTestRequest(t, tc.query, platformv1.Identity{Subject: subject, Groups: []string{group}}, transport)
				p := expectAdviceProblem(t, r)
				if p.Status != http.StatusBadRequest || p.Code != "invalid" || calls != 1 {
					t.Fatalf("problem=%+v calls=%d", p, calls)
				}
			})
		}
	})
}

func TestAdviceReadDoesNotRecordSpans(t *testing.T) {
	var pool pgxpool.Pool
	calls := 0
	transport := adviceTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != http.MethodGet || req.URL.Path != "/api/alert/v1/evidence" {
			t.Errorf("unexpected read %s %s", req.Method, req.URL.Path)
		}
		return adviceJSONResponse(req, `{"ok":true,"items":[]}`), nil
	})
	httpRequest := httptest.NewRequest(http.MethodGet, "https://aiops:8080/api/aiops/v1/remediation-advice", nil)
	r := &module.Request{
		C: &web.C{Context: context.Background(), Pool: &pool, R: httpRequest},
		S: &module.Server{Name: "aiops", Client: &http.Client{Transport: transport}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	run := investigation{r: r, ctx: ctx, policy: Policy{MaxQueries: 4}}
	var out struct {
		OK bool `json:"ok"`
	}
	if !run.read("alert", "/evidence", &out) || !out.OK || calls != 1 || run.queries != 1 {
		t.Fatalf("read ok=%v out=%+v calls=%d queries=%d", out.OK, out, calls, run.queries)
	}
}

type adviceTripFunc func(*http.Request) (*http.Response, error)

func (f adviceTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func adviceJSONResponse(req *http.Request, body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK, Status: "200 OK",
		Header: http.Header{"Content-Type": []string{"application/json"}},
		Body:   io.NopCloser(strings.NewReader(body)), Request: req,
	}
}

func adviceQuery(kv ...string) string {
	q := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		q.Set(kv[i], kv[i+1])
	}
	return q.Encode()
}

func adviceTestRequest(t *testing.T, rawQuery string, identity platformv1.Identity, transport http.RoundTripper) *module.Request {
	t.Helper()
	httpRequest := httptest.NewRequest(http.MethodGet, "https://aiops:8080/api/aiops/v1/remediation-advice?"+rawQuery, nil)
	return &module.Request{
		C:        &web.C{Context: context.Background(), R: httpRequest, Subject: identity.Subject},
		S:        &module.Server{Name: "aiops", Client: &http.Client{Transport: transport}},
		Identity: identity,
	}
}

func expectAdviceProblem(t *testing.T, r *module.Request) (p web.Problem) {
	t.Helper()
	defer func() {
		v := recover()
		if v == nil {
			t.Fatal("advice did not reject the request")
		}
		p = web.ProblemFor(v)
	}()
	advice(r)
	return web.Problem{}
}

func adviceDecisionTransport(t *testing.T, subject, group string, allow bool, calls *int) http.RoundTripper {
	t.Helper()
	return adviceTripFunc(func(req *http.Request) (*http.Response, error) {
		*calls++
		if req.Method != http.MethodPost || req.URL.Path != "/internal/platform/v1/resources/joint" {
			t.Errorf("unexpected platform call %s %s", req.Method, req.URL.Path)
		}
		var in struct {
			Items []platformv1.Item `json:"items"`
		}
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			t.Errorf("decode joint request: %v", err)
		}
		if len(in.Items) != 1 || in.Items[0].Permission != "aiops.group.analyze" ||
			in.Items[0].Type != "group" || in.Items[0].ID != group {
			t.Errorf("unexpected authorization item: %+v", in.Items)
		}
		decision := platformv1.Decision{Allow: allow, Subject: subject}
		if allow {
			decision.Groups = []string{group}
		}
		return adviceJSONResponse(req, string(web.JSON(decision))), nil
	})
}
