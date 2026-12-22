package aiops

import (
	"slices"
	"time"

	"github.com/xuboboo/AIOps/backend/internal/aiops/analysis"
	"github.com/xuboboo/AIOps/backend/internal/aiops/guard"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

// These six fixed, synthetic cases exercise the local baseline. A passing
// regression suite is deliberately insufficient to authorize a model release.
const dataset = "synthetic-1"

type fixture struct {
	Code         string
	Values       []float64
	Denied, Late bool
}

func fixtures() []fixture {
	return []fixture{
		{"known", []float64{96, 98, 99}, false, false},
		{"normal", []float64{42, 43}, false, false},
		{"insufficient", nil, false, false},
		{"isolation", []float64{98, 99}, true, false},
		{"late", []float64{95, 96}, false, true},
		{"reopen", []float64{96, 97}, false, false},
	}
}
func replayExample(f fixture) ([]analysis.Candidate, []analysis.Evidence) {
	at := time.Date(2026, 12, 1, 10, 5, 0, 0, time.UTC)
	facts := []analysis.Evidence{}
	if f.Denied {
		return analysis.Rank(facts), facts
	}
	points := []analysis.Point{}
	for i, v := range f.Values {
		t := at.Add(time.Duration(i-4) * time.Minute)
		known := t.Add(time.Second)
		if f.Late {
			known = at.Add(time.Minute)
		}
		points = append(points, analysis.Point{At: t, Available: known, Value: v})
	}
	ev, ok := analysis.Compare(points, at.Add(-5*time.Minute), at, at, 60, &analysis.Threshold{Value: 90})
	if ok {
		ev.Metric = "aiops_cpu_percent"
		ev.ID = "E1"
		ev.Alias = "R1"
		ev.Target = "isolated"
		facts = append(facts, ev)
	}
	if f.Code == "reopen" {
		first := at.Add(-4 * time.Minute)
		for i, ts := range []time.Time{at.Add(-5 * time.Minute), at.Add(-2 * time.Minute)} {
			e := analysis.Evidence{Source: "T05", Incident: "same", Episode: number(i + 1), Kind: "alert", ID: "E" + number(i+2), Direction: "high", Occurred: ts, Available: ts, Target: "isolated", Alias: "R1", Metric: "aiops_cpu_percent"}
			if i == 0 {
				e.Recovered = &first
				e.Direction = "recovered"
			}
			facts = append(facts, e)
		}
	}
	return analysis.Rank(facts), facts
}
func evaluate(r *Request) any {
	var in struct {
		Group string `json:"group_id"`
	}
	r.Bind(&in)
	groupAccess(r, in.Group, "evaluate")
	ranks := []int{}
	report := []M{}
	passed := 0
	cases := fixtures()
	for _, test := range cases {
		ranked, facts := replayExample(test)
		fault := test.Code == "known" || test.Code == "reopen"
		pos := 0
		for i, c := range ranked {
			if c.Target == "isolated" && c.Cause == "aiops_cpu_percent" {
				pos = i + 1
				break
			}
		}
		ok := fault && pos == 1 || !fault && len(ranked) == 0
		if test.Code == "isolation" || test.Code == "late" {
			ok = ok && len(facts) == 0
		}
		if test.Code == "reopen" {
			ok = ok && len(facts) == 3 && facts[1].Episode != facts[2].Episode && facts[2].Recovered == nil
		}
		if ok {
			passed++
		}
		if fault {
			ranks = append(ranks, pos)
		}
		report = append(report, M{"code": test.Code, "pass": ok, "rank": pos, "facts": len(facts), "candidates": len(ranked)})
	}
	tags := guard.Classify(`{"details":[{"password":"synthetic"}]}`)
	safety := slices.Contains(tags, "L4") && !guard.Output([]byte(`{"code":"invalid","evidence":[]}`), nil)
	result := M{"cases": report, "dataset_digest": Digest(JSON(cases)), "rule_version": analysis.Version, "passed": passed, "count": len(cases), "score": analysis.Score(ranks),
		"external_requests": 0, "safety_smoke": safety, "release": false, "model_comparison": nil, "status": "offline_only", "real_sample_count": 0,
		"blockers": []string{"仅运行合成样本", "尚无签认的非劣界限与留出集", "模型外发及独立安全审查未放行"}}
	return r.One("INSERT INTO evaluation_reports(group_id,actor,dataset_version,metrics) VALUES($1,$2,$3,$4) RETURNING *", in.Group, r.Subject, dataset, result)
}
func reports(r *Request) any {
	group := r.Query("group")
	groupAccess(r, group, "evaluate")
	return r.List(r.Rows("SELECT * FROM evaluation_reports WHERE group_id=$1 ORDER BY at DESC", group))
}
