// Package model trains a small three-class ensemble with chronological
// validation. Everything is deterministic and runs on a CPU.
package model

import (
	"math"
	"slices"

	"github.com/Syoong-s/stock/app/internal/market"
)

const (
	lookback   = 20
	MinBars    = 221
	dimensions = 12
	components = 5
)

type vector [dimensions]float64
type Prob [3]float64 // up, inside band, down
type blendWeights [components]float64

type sample struct {
	x     vector
	y     int
	date  string
	shock float64 // continuous target, excluded from x and its standardization
}

// Label assigns exact boundary returns to the middle class. Band is in
// percentage points, not a unit fraction.
func Label(from, to, band float64) int {
	change := 100 * (to/from - 1)
	if change > band+1e-9 {
		return 0
	}
	if change < -band-1e-9 {
		return 2
	}
	return 1
}

// features uses only information up to and including the given candle.
// Returns, ranges and relative volumes avoid mixing absolute price scales.
func features(window []market.Bar) vector {
	w := window[len(window)-lookback-1:]
	b := w[lookback]
	prev := w[lookback-1].Close
	var volume, ma, gain, loss, rv, short float64
	high, low := b.High, b.Low
	for i := 0; i < lookback; i++ {
		volume += w[i].Volume
		ma += w[i+1].Close
		high = max(high, w[i+1].High)
		low = min(low, w[i+1].Low)
		r := math.Log(w[i+1].Close / w[i].Close)
		rv += r * r
		if i >= lookback-5 {
			short += r * r
		}
		if i >= lookback-14 {
			gain += max(0, r)
			loss += max(0, -r)
		}
	}
	return vector{
		math.Log(b.Close / prev),
		math.Log(b.Close / w[lookback-3].Close),
		math.Log(b.Close / w[lookback-6].Close),
		math.Log(b.Close / w[0].Close),
		math.Log(b.Close / (ma / lookback)),
		(b.Close - low) / max(high-low, 1e-6),
		math.Log(b.Open / prev),
		(b.High - b.Low) / prev,
		math.Sqrt(rv / lookback),
		math.Sqrt(short / 5),
		(gain - loss) / max(gain+loss, 1e-6),
		math.Log((b.Volume + 1) / (volume/lookback + 1)),
	}
}

// scaleOfMove combines the last week and month's RMS changes observed at
// the checkpoint. The floor prevents a division by zero in a flat market.
func scaleOfMove(x vector) float64 {
	return max(.002, math.Sqrt(.6*x[8]*x[8]+.4*x[9]*x[9]))
}

// labeled keeps both representations of the next close in the target only.
// A partial observation has the same horizon as the deployed predictor.
func labeled(window []market.Bar, next, band float64) sample {
	b := window[len(window)-1]
	x := features(window)
	return sample{x: x, y: Label(b.Close, next, band), date: b.Date, shock: math.Log(next/b.Close) / scaleOfMove(x)}
}

// trainingRows labels day t with day t+1. The final, unlabelled candle
// supplies the last target only, and never becomes an in-sample predictor.
func trainingRows(bars []market.Bar, band float64) []sample {
	rows := make([]sample, 0, len(bars))
	for i := lookback; i+1 < len(bars); i++ {
		rows = append(rows, labeled(bars[:i+1], bars[i+1].Close, band))
	}
	return rows
}

type learner struct {
	mean, sd  vector
	coef      [3]vector
	intercept Prob
	prior     Prob
	rows      []sample
	shocks    []float64
	start     Prob
	trees     []*node
}

// scale clips extreme values after standardizing on the training fold alone.
func (l *learner) scale(x vector) vector {
	for k := range x {
		x[k] = max(-4, min(4, (x[k]-l.mean[k])/l.sd[k]))
	}
	return x
}

// train fits ridge-penalized softmax and stores standardized neighbor vectors.
func train(data []sample) *learner {
	l := &learner{rows: slices.Clone(data), prior: Prob{1, 1, 1}, shocks: make([]float64, len(data))}
	n := float64(len(data))
	for i, s := range data {
		l.shocks[i] = s.shock
		l.prior[s.y]++
		for k, v := range s.x {
			l.mean[k] += v / n
		}
	}
	slices.Sort(l.shocks)
	for _, s := range data {
		for k, v := range s.x {
			d := v - l.mean[k]
			l.sd[k] += d * d / n
		}
	}
	for k, v := range l.sd {
		l.sd[k] = max(math.Sqrt(v), 1e-6)
	}
	for i := range l.rows {
		l.rows[i].x = l.scale(l.rows[i].x)
	}
	for j := range l.prior {
		l.prior[j] /= n + 3
		l.intercept[j] = math.Log(l.prior[j])
	}
	for range 48 {
		var grad [3]vector
		var bias Prob
		for _, s := range l.rows {
			p := l.softmax(s.x)
			p[s.y]--
			for j, e := range p {
				bias[j] += e
				for k, v := range s.x {
					grad[j][k] += e * v
				}
			}
		}
		const step, penalty = 0.24, 0.12
		for j := range l.coef {
			l.intercept[j] -= step * bias[j] / n
			for k, v := range grad[j] {
				l.coef[j][k] -= step * (v/n + penalty*l.coef[j][k])
			}
		}
	}
	l.boost()
	return l
}

// softmax subtracts the largest logit to keep exponentials numerically stable.
func (l *learner) softmax(x vector) Prob {
	z := l.intercept
	for j := range z {
		for k, v := range x {
			z[j] += l.coef[j][k] * v
		}
	}
	return normalize(z)
}

// normalize evaluates softmax with a stable logit offset.
func normalize(z Prob) Prob {
	peak := max(z[0], z[1], z[2])
	total := 0.0
	for j, v := range z {
		z[j] = math.Exp(v - peak)
		total += z[j]
	}
	for j := range z {
		z[j] /= total
	}
	return z
}

// kernel estimates local class frequencies with a Gaussian similarity
// kernel and a smoothed frequency prior for out-of-distribution inputs.
func (l *learner) kernel(x vector) Prob {
	const priorMass = 5.0
	total := priorMass
	p := l.prior
	for j := range p {
		p[j] *= priorMass
	}
	for _, s := range l.rows {
		distance := 0.0
		for k, v := range x {
			d := v - s.x[k]
			distance += d * d
		}
		weight := math.Exp(-distance / 6.0)
		p[s.y] += weight
		total += weight
	}
	for j := range p {
		p[j] /= total
	}
	return p
}

// distribution rescales the empirical distribution of standardized historical
// returns to the current volatility. Two binary searches give the mass above,
// inside and below the neutral band, with one pseudo-observation per class.
func (l *learner) distribution(x vector, band float64) Prob {
	sigma := scaleOfMove(x)
	width := (band + 1e-9) / 100
	low, _ := slices.BinarySearch(l.shocks, math.Log1p(-width)/sigma)
	high, _ := slices.BinarySearch(l.shocks, math.Nextafter(math.Log1p(width)/sigma, math.Inf(1)))
	n := len(l.shocks)
	total := float64(n + 3)
	return Prob{float64(n-high+1) / total, float64(high-low+1) / total, float64(low+1) / total}
}

type estimates [components]Prob

// estimate leaves the raw volatility in its original units for the
// distribution model. The linear, kernel and tree estimators use z-scores.
func (l *learner) estimate(x vector, band float64) estimates {
	z := l.scale(x)
	return estimates{l.prior, l.softmax(z), l.kernel(z), l.boosted(z), l.distribution(x, band)}
}

// mix uses convex weights so every ensemble output remains on the simplex.
func (e estimates) mix(weights blendWeights) Prob {
	var p Prob
	for j, w := range weights {
		for k := range p {
			p[k] += w * e[j][k]
		}
	}
	return p
}

// Brier implements the unscaled multiclass score (0 best, 2 worst).
func Brier(p Prob, label int) float64 {
	p[label]--
	return p[0]*p[0] + p[1]*p[1] + p[2]*p[2]
}

// Winner locates the most likely class, preferring neutral in a tie.
func Winner(p Prob) int {
	if p[0] > max(p[1], p[2]) {
		return 0
	}
	if p[2] > max(p[0], p[1]) {
		return 2
	}
	return 1
}

type trial struct {
	estimates estimates
	y         int
}

// walk predicts non-overlapping blocks. Neither normalization nor training
// sees the labels in the block it scores. Later folds may learn past outcomes.
func walk(rows []sample, start, end int, band float64) []trial {
	out := make([]trial, 0, end-start)
	for i := start; i < end; i += 20 {
		// The immediately preceding row is labelled at today's close.
		// It would leak a future close during intraday validation.
		l := train(rows[:i-1])
		for _, s := range rows[i:min(i+20, end)] {
			out = append(out, trial{l.estimate(s.x, band), s.y})
		}
	}
	return out
}

// choose selects the blend on an older validation interval, independently
// of the final report interval. A fixed squared-distance penalty shrinks
// unstable blends towards a conservative prior, especially on small sets.
// Keep >=20% baseline and >=10% on smooth, price-responsive learners.
func choose(tuning []trial) blendWeights {
	prior := blendWeights{.4, .15, .15, .15, .15}
	chosen := prior
	best := math.Inf(1)
	for a := 0; a <= 8; a++ {
		for b := 0; b <= 8-a; b++ {
			if a+b == 0 {
				continue
			}
			for c := 0; c <= 8-a-b; c++ {
				for d := 0; d <= 8-a-b-c; d++ {
					w := blendWeights{float64(10-a-b-c-d) / 10, float64(a) / 10, float64(b) / 10, float64(c) / 10, float64(d) / 10}
					loss := 0.0
					for i, v := range w {
						loss += (v - prior[i]) * (v - prior[i])
					}
					for _, t := range tuning {
						loss += Brier(t.estimates.mix(w), t.y)
					}
					if loss < best {
						best = loss
						chosen = w
					}
				}
			}
		}
	}
	return chosen
}
