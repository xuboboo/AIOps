package analysis

import (
	"reflect"
	"testing"
	"time"
)

func TestScoreExample(t *testing.T) {
	a := Score([]int{2, 0, -1})
	if *a.Top1 != 0 || *a.Top3 != 0.5 || *a.MRR != 0.25 || Score(nil).MRR != nil {
		t.Fatal(a)
	}
	now := time.Now()
	avg, closed, open := Recovery([][2]time.Time{{now, now.Add(5 * time.Minute)}, {now, now.Add(15 * time.Minute)}, {now, {}}})
	if *avg != 10 || closed != 2 || open != 1 {
		t.Fatal(avg, closed, open)
	}
}
func TestKnownAtAndGaps(t *testing.T) {
	end := time.Now().UTC()
	seq := []Point{}
	for i, v := range []float64{10, 12, 11, 13, 12, 24, 40, 78, 99, 101} {
		at := end.Add(time.Duration(i-9) * time.Minute)
		known := at
		if i == 7 {
			known = end.Add(time.Second)
		}
		seq = append(seq, Point{at, known, v})
	}
	e, ok := Compare(seq, end.Add(-4*time.Minute), end, end, 60, &Threshold{Value: 90})
	if !ok || e.Count != 3 || e.Duration != 0 || *e.Median != 40 || *e.Value != 99 || e.Method != "threshold" {
		t.Fatal(e)
	}
	prior := end.Add(-10 * time.Minute)
	seq = append([]Point{{prior, prior, 9}}, seq...)
	e, ok = Compare(seq, end.Add(-5*time.Minute), end, end, 60, &Threshold{Value: 90})
	if !ok || e.Duration != 60 || e.Method != "mad" || e.Direction != "high" {
		t.Fatal(e)
	}
}
func TestRankingIsStableAndManualIsNotProof(t *testing.T) {
	docs := []Evidence{{Source: "T07", Kind: "document", Direction: "high"}}
	if len(Rank(docs)) != 0 {
		t.Fatal("manual used as observation")
	}
	for _, target := range []string{"d", "c", "b", "a"} {
		docs = append(docs, Evidence{ID: target, Kind: "metric", Target: target, Direction: "high"})
	}
	first := Rank(docs)
	if len(first) != 3 || first[0].Target != "a" || !reflect.DeepEqual(first, Rank(docs)) {
		t.Fatal(first)
	}
}

func TestTaskEvidence(t *testing.T) {
	e := Evidence{ID: "E1", Alias: "R1", Target: "job", Source: "T03", Kind: "job", State: "succeeded", Metric: "completed"}
	if len(Rank([]Evidence{e})) != 0 {
		t.Fatal("successful inspection must not imply an anomaly")
	}
	e.Kind = "build"
	e.State = "failed"
	e.Metric = "code"
	e.Source = "T04"
	got := Rank([]Evidence{e})
	if len(got) != 1 || got[0].Cause != "编译或测试异常" || got[0].Supports[0] != "E1" {
		t.Fatalf("unexpected recommendation %v", got)
	}
	e.Metric = "untrusted"
	if len(Rank([]Evidence{e})) != 0 {
		t.Fatal("unexpected classification accepted")
	}
}
