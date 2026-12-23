// Package analysis contains deterministic, network-independent ranking.
package analysis

import (
	"math"
	"slices"
	"sort"
	"time"
)

const Version = "baseline-1.1"

type Point struct {
	At        time.Time `json:"at"`
	Available time.Time `json:"available_at"`
	Value     float64   `json:"value"`
}
type Threshold struct {
	Value float64 `json:"value"`
	Low   bool    `json:"low"`
}
type Evidence struct {
	Phase     string     `json:"phase,omitempty"`
	State     string     `json:"state,omitempty"`
	Passed    int        `json:"passed,omitempty"`
	ID        string     `json:"evidence_id"`
	Source    string     `json:"source"`
	Kind      string     `json:"kind"`
	Ref       string     `json:"source_ref"`
	Target    string     `json:"resource_id"`
	Version   int        `json:"version"`
	Metric    string     `json:"metric,omitempty"`
	Unit      string     `json:"unit,omitempty"`
	Alias     string     `json:"alias"`
	Occurred  time.Time  `json:"occurred_at"`
	Available time.Time  `json:"available_at"`
	Value     *float64   `json:"value,omitempty"`
	Median    *float64   `json:"median,omitempty"`
	Previous  *float64   `json:"previous_median,omitempty"`
	Limit     *float64   `json:"limit,omitempty"`
	Method    string     `json:"method,omitempty"`
	Direction string     `json:"direction,omitempty"`
	Count     int        `json:"count,omitempty"`
	Gaps      int        `json:"gaps,omitempty"`
	Duration  int        `json:"duration_seconds,omitempty"`
	First     *time.Time `json:"first_abnormal,omitempty"`
	Last      *time.Time `json:"last_abnormal,omitempty"`
	Incident  string     `json:"incident_id,omitempty"`
	Episode   string     `json:"episode_id,omitempty"`
	Recovered *time.Time `json:"recovered_at,omitempty"`
	Library   string     `json:"library_id,omitempty"`
	Line      int        `json:"line,omitempty"`
	Digest    string     `json:"digest,omitempty"`
}
type Candidate struct {
	Target   string   `json:"resource_id"`
	Alias    string   `json:"alias"`
	Cause    string   `json:"cause"`
	Score    int      `json:"score"`
	Supports []string `json:"supports"`
	Against  []string `json:"against"`
	Missing  []string `json:"missing"`
	Check    string   `json:"check"`
}

func Median(values []float64) float64 {
	if len(values) == 0 {
		return math.NaN()
	}
	seq := slices.Clone(values)
	sort.Float64s(seq)
	n := len(seq)
	return seq[(n-1)/2]/2 + seq[n/2]/2
}
func visible(points []Point, from, until, cutoff time.Time) []Point {
	out := []Point{}
	for _, p := range points {
		if !p.At.Before(from) && p.At.Before(until) && !p.At.After(cutoff) && !p.Available.After(cutoff) && !p.Available.IsZero() && !math.IsNaN(p.Value) && !math.IsInf(p.Value, 0) {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}
func numbers(seq []Point) []float64 {
	out := []float64{}
	for _, pt := range seq {
		out = append(out, pt.Value)
	}
	return out
}
func Compare(points []Point, from, until, cutoff time.Time, step int, threshold *Threshold) (Evidence, bool) {
	seq := visible(points, from, until, cutoff)
	if len(seq) == 0 || step <= 0 {
		return Evidence{}, false
	}
	prior := visible(points, from.Add(-until.Sub(from)), from, cutoff)
	med := Median(numbers(seq))
	last := seq[len(seq)-1]
	v := Evidence{Source: "T02", Kind: "metric", Value: &last.Value, Median: &med, Count: len(seq), Occurred: last.At, Available: last.Available, Direction: "unknown", Method: "insufficient"}
	low := threshold != nil && threshold.Low
	if len(prior) > 0 {
		before := Median(numbers(prior))
		v.Previous = &before
		if len(prior) >= 5 {
			dev := []float64{}
			for _, n := range prior {
				dev = append(dev, math.Abs(n.Value-before))
			}
			if mad := Median(dev); mad > 0 {
				limit := before + 4.4478*mad
				if low {
					limit = before - 4.4478*mad
				}
				v.Limit = &limit
				v.Method = "mad"
			}
		}
	}
	if v.Limit == nil && threshold != nil {
		v.Limit = &threshold.Value
		v.Method = "threshold"
	}
	var previous time.Time
	gap := time.Duration(step) * time.Second * 3 / 2
	for _, p := range seq {
		if p.Available.After(v.Available) {
			v.Available = p.Available
		}
		if v.Limit == nil {
			continue
		}
		if low && p.Value < *v.Limit || !low && p.Value > *v.Limit {
			if v.First == nil {
				v.First = &p.At
			}
			if !previous.IsZero() && p.At.Sub(previous) <= gap {
				v.Duration += int(p.At.Sub(previous).Seconds())
			}
			v.Last = &p.At
			previous = p.At
		} else {
			previous = time.Time{}
		}
	}
	if v.First != nil {
		v.Direction = "high"
		if low {
			v.Direction = "low"
		}
	} else if v.Limit != nil {
		v.Direction = "within"
	}
	return v, true
}
func Rank(facts []Evidence) []Candidate {
	candidates := map[string]*Candidate{}
	first := map[string]time.Time{}
	for _, f := range facts {
		if f.Kind == "job" || f.Kind == "build" {
			if f.State == "succeeded" {
				continue
			}
			hint, found := executionHints[f.Metric]
			if !found {
				continue
			}
			key := f.Target + "\n" + f.Metric
			candidates[key] = &Candidate{Target: f.Target, Alias: f.Alias, Cause: hint[0], Check: hint[1], Supports: []string{f.ID}, Against: []string{}, Missing: []string{"仅有结束状态和分类摘要，未读取原始输出"}, Score: 20}
			first[key] = f.Occurred
			continue
		}
		if f.Kind != "metric" && f.Kind != "alert" || f.Direction != "high" && f.Direction != "low" && f.Direction != "recovered" {
			continue
		}
		key := f.Target + "\n" + f.Metric
		if candidates[key] == nil {
			candidates[key] = &Candidate{Target: f.Target, Alias: f.Alias, Cause: f.Metric, Supports: []string{}, Against: []string{}, Missing: []string{}, Check: "核对同一时间窗的原始趋势、上游请求与依赖状态"}
		}
		v := candidates[key]
		v.Supports = append(v.Supports, f.ID)
		stamp := f.Occurred
		if f.First != nil {
			stamp = *f.First
		}
		if first[key].IsZero() || stamp.Before(first[key]) {
			first[key] = stamp
		}
		if f.Kind == "alert" {
			v.Score += 20
			if f.Recovered != nil {
				v.Score -= 6
				v.Against = append(v.Against, f.ID)
			}
		} else {
			v.Score += 32 + min(f.Duration/30, 12)
			if f.Duration == 0 {
				v.Missing = append(v.Missing, "缺少连续异常样本")
			}
			if f.Previous == nil {
				v.Missing = append(v.Missing, "对比窗口无可用样本")
			}
			if f.Gaps > 0 {
				v.Score -= 5
				v.Missing = append(v.Missing, "窗口内有采样缺口")
			}
		}
	}
	out := []Candidate{}
	var earliest time.Time
	for _, ts := range first {
		if earliest.IsZero() || ts.Before(earliest) {
			earliest = ts
		}
	}
	for key, v := range candidates {
		if first[key].Equal(earliest) {
			v.Score += 4
		}
		for _, f := range facts {
			if f.Target == v.Target && f.Metric == v.Cause && f.Direction == "within" && f.Gaps == 0 {
				v.Against = append(v.Against, f.ID)
				v.Score -= 10
			}
		}
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		return a.Cause < b.Cause
	})
	return out[:min(len(out), 3)]
}

var executionHints = map[string][2]string{
	"code":        {"编译或测试异常", "检查失败阶段的预期输出及锁定提交的差异"},
	"permission":  {"授权或账号未通过核验", "核对发起人、审批时效、账号和绑定范围"},
	"policy":      {"策略或身份校验失败", "核对受信来源与所选执行策略，先确认目标身份"},
	"environment": {"执行环境异常", "检查网络可达性、节点在线状态以及节点能力与目标范围"},
	"artifact":    {"制品校验异常", "核对归档状态和目标制品摘要"},
	"check":       {"检查未通过", "复核失败检查项及其结果格式"},
	"execution":   {"执行步骤异常", "检查已完成、失败及跳过的步骤，确认实际影响范围"},
	"uncertain":   {"执行结果待核验", "暂停重跑，先核对远端状态和节点回执"},
}
