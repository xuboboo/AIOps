package aiops

import (
	"context"
	"strconv"
	"time"

	"github.com/xuboboo/AIOps/backend/internal/aiops/analysis"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

const (
	defaultAdviceMinutes = 60
	maxAdviceMinutes     = 240
	maxAdviceEvidence    = 80
	maxAdviceCauses      = 8
	adviceQuestion       = "告警处置建议"
)

type adviceWindow struct {
	Minutes int    `json:"minutes"`
	Cutoff  string `json:"cutoff"`
	From    string `json:"from"`
}

type adviceResponse struct {
	IncidentID  string               `json:"incident_id"`
	EpisodeID   string               `json:"episode_id"`
	GroupID     string               `json:"group_id"`
	TargetID    string               `json:"target_id"`
	Environment string               `json:"environment"`
	Mode        string               `json:"mode"`
	Status      string               `json:"status"`
	Window      adviceWindow         `json:"window"`
	Evidence    []analysis.Evidence  `json:"evidence"`
	Causes      []analysis.Candidate `json:"causes"`
	Gaps        []string             `json:"gaps"`
	Queries     int                  `json:"queries"`
	GeneratedAt string               `json:"generated_at"`
}

// adviceTime keeps sub-second precision so every evidence timestamp inside the
// window remains comparable with the displayed cutoff.
func adviceTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func parseAdviceMinutes(raw string) (int, bool) {
	if raw == "" {
		return defaultAdviceMinutes, true
	}
	minutes, err := strconv.Atoi(raw)
	if err != nil || minutes < 1 || minutes > maxAdviceMinutes {
		return 0, false
	}
	return minutes, true
}

// adviceStatus keeps the existing investigation precedence: exhausting the
// query budget or the context wins over an otherwise insufficient result.
func adviceStatus(mode string, facts []analysis.Evidence, causes []analysis.Candidate, queries, maxQueries int, ctxErr error) string {
	if queries >= maxQueries || ctxErr != nil {
		return "degraded"
	}
	if len(causes) == 0 && !(mode == "job" && len(facts) == 1 && facts[0].State == "succeeded") {
		return "insufficient"
	}
	return "baseline"
}

// buildAdviceResponse only shapes already-collected facts and ranked causes;
// it performs no I/O and returns non-nil slices for stable JSON arrays.
func buildAdviceResponse(run *investigation, group string, causes []analysis.Candidate, ctxErr error, generatedAt time.Time) adviceResponse {
	nEvidence := min(len(run.facts), maxAdviceEvidence)
	evidence := make([]analysis.Evidence, 0, nEvidence)
	evidence = append(evidence, run.facts[:nEvidence]...)

	nCauses := min(len(causes), maxAdviceCauses)
	ranked := make([]analysis.Candidate, 0, nCauses)
	ranked = append(ranked, causes[:nCauses]...)

	gaps := make([]string, 0, len(run.missing))
	gaps = append(gaps, run.missing...)

	targetID := ""
	if len(run.scope.Targets) > 0 {
		targetID = run.scope.Targets[0].ID
	}
	return adviceResponse{
		IncidentID:  run.scope.Incident,
		EpisodeID:   run.scope.Episode,
		GroupID:     group,
		TargetID:    targetID,
		Environment: run.scope.Environment,
		Mode:        run.mode,
		Status:      adviceStatus(run.mode, run.facts, causes, run.queries, run.policy.MaxQueries, ctxErr),
		Window: adviceWindow{
			Minutes: run.scope.Minutes,
			Cutoff:  adviceTime(run.end),
			From:    adviceTime(run.start),
		},
		Evidence:    evidence,
		Causes:      ranked,
		Gaps:        gaps,
		Queries:     run.queries,
		GeneratedAt: adviceTime(generatedAt),
	}
}

// advice is a read-only, alert-scoped investigation: it collects the same
// evidence and deterministic ranking as analyze, but stores neither an
// analysis_run nor its references/candidates, and never invokes a model.
func advice(r *Request) any {
	group := r.Query("group_id")
	groupAccess(r, group, "analyze")

	incident := r.Query("incident_id")
	episode := r.Query("episode_id")
	minutes, validMinutes := parseAdviceMinutes(r.Query("minutes"))
	Require(IsID(incident), "无效告警标识")
	Require(IsID(episode), "无效故障轮次标识")
	Require(validMinutes, "时间窗需为 1 到 240 分钟")

	cfg, rev := policy(r, group)
	cutoff := Now()
	start := cutoff.Add(-time.Duration(minutes) * time.Minute)
	ctx, stop := context.WithTimeout(r.Context, time.Duration(cfg.Timeout)*time.Second)
	defer stop()

	run := investigation{
		r: r, ctx: ctx, policy: cfg, rev: rev, start: start, end: cutoff,
		aliases: map[string]string{}, checks: []check{}, facts: []analysis.Evidence{}, missing: []string{},
		// Opening a trace span would write protected_spans when it finishes.
		recordSpans: false,
	}
	run.scope = run.plan(Input{
		Group: group, Incident: incident, Episode: episode, Minutes: minutes,
		Confirm: true, Question: adviceQuestion, Cutoff: cutoff,
	})
	run.collect()
	causes := analysis.Rank(run.facts)
	return buildAdviceResponse(&run, group, causes, ctx.Err(), Now())
}
