package main

import (
	"math"
	"slices"
)

// All calculations use the observations, never the chart extrema.
type statistics struct {
	Count  int      `json:"count"`
	Min    *float64 `json:"min"`
	Max    *float64 `json:"max"`
	Mean   *float64 `json:"mean"`
	Median *float64 `json:"median"`
	SD     *float64 `json:"sd"`
	Range  *float64 `json:"range"`
	P05    *float64 `json:"p05"`
	P95    *float64 `json:"p95"`
	MAD    *float64 `json:"mad"`
}
type accuracy struct {
	Bias  *float64 `json:"bias"`
	MAE   *float64 `json:"mae"`
	RMSE  *float64 `json:"rmse"`
	Worst *float64 `json:"max_abs_error"`
}

func numeric(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	if v == 0 {
		v = 0
	}
	return &v
}
func quantile(sorted []float64, fraction float64) float64 {
	x := float64(len(sorted)-1) * fraction
	i := int(x)
	if x == float64(i) {
		return sorted[i]
	}
	return sorted[i] + (x-float64(i))*(sorted[i+1]-sorted[i])
}
func describe(values []float64) statistics {
	n := len(values)
	s := statistics{Count: n}
	if n == 0 {
		return s
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	s.Min, s.Max = numeric(sorted[0]), numeric(sorted[n-1])
	s.Range = numeric(sorted[n-1] - sorted[0])
	s.Median, s.P05, s.P95 = numeric(quantile(sorted, .5)), numeric(quantile(sorted, .05)), numeric(quantile(sorted, .95))
	// Center before accumulating, then use a scaled Euclidean norm.
	if s.Median == nil {
		return s
	}
	center := *s.Median
	mean := 0.
	for i, v := range values {
		mean += ((v - center) - mean) / float64(i+1)
	}
	s.Mean = numeric(center + mean)
	norm := 0.
	for i, v := range sorted {
		norm = math.Hypot(norm, v-center-mean)
		sorted[i] = math.Abs(v - center)
	}
	if n > 1 {
		s.SD = numeric(norm / math.Sqrt(float64(n-1)))
	}
	slices.Sort(sorted)
	s.MAD = numeric(quantile(sorted, .5))
	return s
}

// Combine plateau mean errors and mean squares, retaining within-step spread.
type errorPool struct{ weight, bias, absolute, squares, worst float64 }

func (a *errorPool) add(bias, absolute, squares, worst, weight float64) {
	a.weight += weight
	a.bias += (bias - a.bias) * weight / a.weight
	a.absolute += (absolute - a.absolute) * weight / a.weight
	a.squares += (squares - a.squares) * weight / a.weight
	a.worst = max(a.worst, worst)
}
func (a errorPool) result() accuracy {
	if a.weight == 0 {
		return accuracy{}
	}
	return accuracy{numeric(a.bias), numeric(a.absolute), numeric(math.Sqrt(a.squares)), numeric(a.worst)}
}
func compareReference(values []float64, ref *float64) errorPool {
	var a errorPool
	if ref != nil {
		for _, v := range values {
			d := v - *ref
			a.add(d, math.Abs(d), d*d, math.Abs(d), 1)
		}
	}
	return a
}
func variationReduction(raw, filtered *float64) *float64 {
	if raw == nil || filtered == nil || *raw == 0 {
		return nil
	}
	return numeric(100 * (1 - *filtered / *raw))
}

type seriesPoint struct {
	At    int64   `json:"at"`
	Value float64 `json:"value"`
	Break bool    `json:"break,omitempty"`
}
type trace struct {
	Node   string        `json:"node"`
	Field  string        `json:"field"`
	Unit   string        `json:"unit"`
	Points []seriesPoint `json:"points"`
}

// A gap inside a bucket must also break the paths on either side.
func reduceSeries(in []seriesPoint, from, to, period int64) []seriesPoint {
	width := max(1, (to-from+299)/300)
	out := make([]seriesPoint, 0, min(1200, len(in)))
	split := true
	for i := 0; i < len(in); {
		j, lo, hi := i, i, i
		broken := false
		for j < len(in) && (in[j].At-from)/width == (in[i].At-from)/width {
			if in[j].Break || j > 0 && in[j].At-in[j-1].At > period*3/2 {
				if j == i {
					split = true
				} else {
					broken = true
				}
			}
			if in[j].Value < in[lo].Value {
				lo = j
			}
			if in[j].Value > in[hi].Value {
				hi = j
			}
			j++
		}
		last := -1
		for _, k := range []int{i, min(lo, hi), max(lo, hi), j - 1} {
			if k == last {
				continue
			}
			p := in[k]
			p.Break = split || broken
			out = append(out, p)
			split = false
			last = k
		}
		split = broken
		i = j
	}
	return out
}

func progression(p []seriesPoint) *float64 {
	if len(p) < 3 {
		return nil
	}
	points := make([]saiPoint, len(p))
	for i, x := range p {
		points[i] = saiPoint{at: x.At, value: x.Value}
	}
	v, ok := regression(points, p[len(p)-1].At, 0)
	if !ok {
		return nil
	}
	return numeric(v)
}
