package model

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/Syoong-s/stock/app/internal/market"
)

// sampleBars generates a repeatable synthetic history with volatility changes.
func sampleBars(n int) []market.Bar {
	r := rand.New(rand.NewPCG(812, 37))
	out := make([]market.Bar, 0, n)
	price := 100.0
	for day := time.Date(2024, 1, 2, 0, 0, 0, 0, market.Beijing); len(out) < n; day = day.AddDate(0, 0, 1) {
		if !market.TradingDay(day) {
			continue
		}
		open := price
		price *= math.Exp(0.01 * r.NormFloat64())
		out = append(out, market.Bar{Date: day.Format(time.DateOnly), Open: open, Close: price, Low: min(open, price) * .997, High: max(open, price) * 1.003, Volume: float64(100000 + r.IntN(200000))})
	}
	return out
}

// TestLabels preserves the closed neutral interval at exact tick boundaries.
func TestLabels(t *testing.T) {
	for _, tc := range []struct {
		to   float64
		want int
	}{{99.49, 2}, {99.5, 1}, {100, 1}, {100.5, 1}, {100.51, 0}} {
		if got := Label(100, tc.to, .5); got != tc.want {
			t.Errorf("%v got %d", tc, got)
		}
	}
	if Brier(Prob{1, 0, 0}, 0) != 0 || Brier(Prob{1, 0, 0}, 2) != 2 {
		t.Fatal("invalid class score")
	}
}

// TestConditionalDistribution checks inclusive band endpoints, an empirical
// skew, a flat market and the effect of an increase in observable volatility.
func TestConditionalDistribution(t *testing.T) {
	x := vector{8: .01, 9: .01}
	var l learner
	for _, to := range []float64{99.49, 99.5, 100, 100.50, 100.51, 100.52} {
		l.shocks = append(l.shocks, math.Log(to/100)/scaleOfMove(x))
	}
	got := l.distribution(x, .5)
	checkSimplex(t, got)
	if got != (Prob{3.0 / 9, 4.0 / 9, 2.0 / 9}) {
		t.Fatal("class boundaries or direction reversed", got)
	}
	quiet := l.distribution(vector{}, .5)
	volatile := l.distribution(vector{8: .03, 9: .04}, .5)
	checkSimplex(t, quiet)
	checkSimplex(t, volatile)
	if !(quiet[1] > got[1] && got[1] > volatile[1]) {
		t.Fatal("neutral probability must shrink at higher volatility", quiet, got, volatile)
	}
	base := sampleBars(lookback + 1)
	current := base[len(base)-1].Close
	first := labeled(base, current*1.05, .5)
	last := labeled(base, current*.94, .5)
	if first.x != last.x || first.y != 0 || last.y != 2 || first.shock <= 0 || last.shock >= 0 {
		t.Fatal("next close belongs to the targets only")
	}
}

// checkSimplex requires finite, normalized three-class predictions.
func checkSimplex(t *testing.T, p Prob) {
	t.Helper()
	sum := 0.0
	for _, v := range p {
		if !(v >= 0 && v <= 1) {
			t.Fatal(p)
		}
		sum += v
	}
	if math.Abs(sum-1) > 1e-10 {
		t.Fatal(p)
	}
}

// TestChronology mutates the partial and future bars, then all holdout labels.
// Earlier predictions, fitted transforms and tuning must remain unchanged.
func TestChronology(t *testing.T) {
	bars := sampleBars(335)
	cut := 305
	if _, err := Train(bars[:MinBars-1], bars[cut].Date, .5); err == nil {
		t.Fatal("accepted small sample")
	}
	f, err := Train(bars, bars[cut].Date, .5)
	if err != nil {
		t.Fatal(err)
	}
	altered := slices.Clone(bars)
	for i := cut; i < len(altered); i++ {
		altered[i].Close = 100000
		altered[i].High = 120000
		altered[i].Volume = 1e10
	}
	g, err := Train(altered, bars[cut].Date, .5)
	if err != nil || f.Metrics != g.Metrics {
		t.Fatalf("future data leaked: %v %+v %+v", err, f.Metrics, g.Metrics)
	}
	if f.Metrics.Samples != cut-lookback-1 || f.Metrics.Tested != 85 || f.Metrics.To != bars[cut-2].Date {
		t.Fatal(f.Metrics)
	}
	if f.Metrics.Weights[0] < .2 || f.Metrics.Accuracy > 1 || f.Metrics.Brier > 2 {
		t.Fatal(f.Metrics)
	}
	featuresAtCut := features(bars[:cut+1])
	for _, p := range f.learner.estimate(featuresAtCut, .5) {
		checkSimplex(t, p)
	}
	if f.learner.estimate(featuresAtCut, .5) != g.learner.estimate(featuresAtCut, .5) {
		t.Fatal("fitted model changed")
	}
	rows := trainingRows(bars, .5)
	first := walk(rows, 170, 190, .5)
	for i := 170; i < 190; i++ {
		rows[i].y = (rows[i].y + 1) % 3
		rows[i].shock += 1000
	}
	second := walk(rows, 170, 190, .5)
	for i := range first {
		if first[i].estimates != second[i].estimates {
			t.Fatal("holdout labels used to predict their own block")
		}
	}
}

// TestCurrentSnapshot checks that the same fit can continuously update and
// that mismatched price bases block numerical output.
func TestCurrentSnapshot(t *testing.T) {
	bars := sampleBars(300)
	q := market.Quote{At: mustDate(bars[299].Date).Add(14 * time.Hour), Previous: bars[298].Close, Bar: bars[299]}
	f, err := Train(bars, q.Date, .5)
	if err != nil {
		t.Fatal(err)
	}
	w := market.Week{Quote: q}
	first := f.Predict(w, nil, 55)
	if !first.Ready || !first.Intraday || first.AI || first.Local != first.Prob {
		t.Fatal(first)
	}
	checkSimplex(t, first.Prob)
	w.Quote.Close *= 1.01
	w.Quote.High = max(w.Quote.High, w.Quote.Close)
	second := f.Predict(w, nil, 55)
	if second.Trend.FiveDay == first.Trend.FiveDay {
		t.Fatal("live quote did not reach the feature vector")
	}
	w.Quote.Previous *= 1.5
	if f.Predict(w, nil, 55).Ready {
		t.Fatal("mismatched reference accepted")
	}
}

// TestFusionCaps verifies expiry, opposing evidence, priced-in news, drift,
// bounded influence and the weaker weight after a poor live audit.
func TestFusionCaps(t *testing.T) {
	q := market.Quote{Bar: market.Bar{Close: 100}}
	p := Prob{.45, .15, .4}
	base := Context{Evidence: Evidence{Company: 1, Industry: 1, Group: 1, Market: 1, Surprise: 1, Confidence: 1}, SourceWeight: 1, Remaining: 1, Reference: 100}
	predict := func(c Context, local Prob) Forecast {
		out := Forecast{Local: local, Prob: local, Trend: Trend{Volatility: 2}}
		combine(&out, &c, q)
		checkSimplex(t, out.Prob)
		if math.Abs(out.Shift) > .0500001 || out.Prob[1] != local[1] {
			t.Fatal(out)
		}
		return out
	}
	full := predict(base, p)
	if !full.AI || math.Abs(full.Shift-.05) > 1e-10 {
		t.Fatal(full)
	}
	c := base
	c.Remaining = 0
	if v := predict(c, p); v.AI || v.Prob != p {
		t.Fatal(v)
	}
	c = base
	c.PricedIn = 1
	if v := predict(c, p); v.Prob != p {
		t.Fatal(v)
	}
	c = base
	c.Reference = 90
	if v := predict(c, p); v.AI || !v.Diverged {
		t.Fatal(v)
	}
	c = base
	c.Audit = Audit{Days: 20, Local: .60, Combined: .66}
	if v := predict(c, p); v.Shift >= full.Shift/2 {
		t.Fatal(v)
	}
	c = base
	c.SourceWeight = .5
	if v := predict(c, p); math.Abs(v.Shift-.025) > 1e-10 {
		t.Fatal(v)
	}
	if v := predict(base, Prob{.2, .2, .6}); !v.Conflict || v.Shift >= .02 {
		t.Fatal(v)
	}
	if v := predict(base, Prob{.98, .019, .001}); v.Prob[2] <= 0 {
		t.Fatal(v)
	}
}

// TestDecisionGates separates forecast probability from an actionable label.
func TestDecisionGates(t *testing.T) {
	q := market.Quote{Bar: market.Bar{Close: 10}}
	m := &Metrics{Brier: .51, Baseline: .61}
	f := Forecast{Metrics: m, Local: Prob{.6, .3, .1}, Prob: Prob{.6, .3, .1}}
	if a, _ := decision(f, 55, q, nil); a != "买入倾向" {
		t.Fatal(a)
	}
	f.Local = Prob{.2, .2, .6}
	f.Prob = f.Local
	if a, _ := decision(f, 55, q, nil); a != "卖出倾向" {
		t.Fatal(a)
	}
	if a, _ := decision(f, 65, q, nil); a != "观望" {
		t.Fatal(a)
	}
	q.LimitDown = 10
	if a, _ := decision(f, 55, q, nil); a != "观望" {
		t.Fatal(a)
	}
	q.LimitDown = 0
	f.AI = true
	if a, _ := decision(f, 55, q, &Context{Evidence: Evidence{Risk: .95}}); a != "观望" {
		t.Fatal(a)
	}
	f.AI = false
	m.Brier = .62
	if a, _ := decision(f, 55, q, nil); a != "观望" {
		t.Fatal(a)
	}
}

// TestSameMinuteVolume prevents future intraday points from driving the
// remaining-volume estimate and excludes today's unfinished session.
func TestSameMinuteVolume(t *testing.T) {
	w := market.Week{Quote: market.Quote{At: mustDate("2026-12-18").Add(10 * time.Hour), Bar: market.Bar{Date: "2026-12-18", Volume: 50}}}
	for _, date := range []string{"2026-12-16", "2026-12-17", "2026-12-18"} {
		w.Minutes = append(w.Minutes, market.Session{Date: date, Points: [][]float64{{1000, 10, 25}, {1100, 10, 75}, {1500, 10, 100}}})
	}
	v, n := volumeAtClose(w, []market.Bar{{Volume: 100}})
	if n != 2 || v != 125 {
		t.Fatal(n, v)
	}
}

// BenchmarkTrain measures the full rolling validation and final refit.
func BenchmarkTrain(b *testing.B) {
	bars := sampleBars(600)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Train(bars, bars[599].Date, .5); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkPredict measures incremental computation with a cached daily fit.
func BenchmarkPredict(b *testing.B) {
	bars := sampleBars(600)
	q := market.Quote{At: mustDate(bars[599].Date).Add(15 * time.Hour), Bar: bars[599], Previous: bars[598].Close}
	f, err := Train(bars, q.Date, .5)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		f.Predict(market.Week{Quote: q}, nil, 55)
	}
}
