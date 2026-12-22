package analysis

import "time"

type Accuracy struct {
	Comparable int      `json:"comparable"`
	First      int      `json:"top_1_hits"`
	Third      int      `json:"top_3_hits"`
	Top1       *float64 `json:"top_1"`
	Top3       *float64 `json:"top_3"`
	MRR        *float64 `json:"mrr"`
}

func Score(ranks []int) Accuracy {
	var a Accuracy
	total := 0.
	for _, k := range ranks {
		if k < 0 {
			continue
		} // not expert-confirmed, or a changed scope
		a.Comparable++
		if k > 0 {
			total += 1 / float64(k)
		}
		if k == 1 {
			a.First++
		}
		if k > 0 && k <= 3 {
			a.Third++
		}
	}
	if a.Comparable > 0 {
		a.Top1 = new(float64)
		a.Top3 = new(float64)
		a.MRR = new(float64)
		*a.Top1 = float64(a.First) / float64(a.Comparable)
		*a.Top3 = float64(a.Third) / float64(a.Comparable)
		*a.MRR = total / float64(a.Comparable)
	}
	return a
}
func Recovery(intervals [][2]time.Time) (minutes *float64, closed int, open int) {
	total := 0.
	for _, v := range intervals {
		if v[0].IsZero() || v[1].Before(v[0]) || v[1].IsZero() {
			open++
			continue
		}
		total += v[1].Sub(v[0]).Minutes()
		closed++
	}
	if closed > 0 {
		avg := total / float64(closed)
		minutes = &avg
	}
	return
}
