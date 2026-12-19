package model

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/Syoong-s/stock/app/internal/market"
)

// TestTradingPoint includes lunch, overnight clock zones, midpoint rounding
// and the transition to daily observations at the end of continuous trading.
func TestTradingPoint(t *testing.T) {
	for at, want := range map[string]int{"09:31": 930, "09:44": 930, "09:45": 1000, "10:15": 1030, "11:30": 1130, "12:45": 1130, "13:08": 1130, "13:16": 1330, "14:20": 1430, "14:45": 1500, "15:30": 1500} {
		v, err := time.ParseInLocation("15:04", at, market.Beijing)
		if err != nil || tradingPoint(v.UTC()) != want {
			t.Fatalf("%s -> %d", at, tradingPoint(v))
		}
	}
}

// TestObservation confirms that the historical partial candle never uses
// a later print, not even the same day's low, volume or adjusted close.
func TestObservation(t *testing.T) {
	b := market.Bar{Date: "2026-12-18", Open: 5, Close: 6, High: 7, Low: 3, Volume: 1e6}
	raw := market.Bar{Date: b.Date, Open: 10, Close: 11, High: 12, Low: 9, Volume: 100}
	periods := []market.HalfHour{{Bar: raw, End: 1000}, {Bar: raw, End: 1030}, {Bar: raw, End: 1130}}
	partial, ok := observation(b, periods, 1030)
	if !ok || partial.Open != 5 || partial.High != 6 || partial.Low != 4.5 || partial.Close != 5.5 || partial.Volume != 200 {
		t.Fatal(partial)
	}
	b.Close, b.Low, b.High, b.Volume = 1, 0.5, 500, 999
	periods[2].Close = 1000
	if got, ok := observation(b, periods, 1030); !ok || got != partial {
		t.Fatal("leaked future candle")
	}
	if _, ok := observation(b, periods, 1130); ok {
		t.Fatal("accepted missing 11:00 interval")
	}
}

// TestIntradayFit exercises training and real-time inference, including the
// fallback when a shorter history cannot support an independent validation.
func TestIntradayFit(t *testing.T) {
	bars := sampleBars(340)
	h := market.History{Bars: bars}
	for _, b := range bars {
		partial := b
		partial.Close = (b.Open + b.Close) / 2
		partial.Volume /= 4
		h.Periods = append(h.Periods, market.HalfHour{Bar: partial, End: 1000})
	}
	q := market.Quote{At: mustDate(bars[339].Date).Add(10 * time.Hour), Previous: bars[338].Close, Bar: h.Periods[339].Bar}
	f, err := TrainForQuote(h, q, .5)
	if err != nil || f.Metrics.Point != 1000 || f.Metrics.Samples != 318 || !f.Matches(q, .5) {
		t.Fatal(f, err)
	}
	rows := matchedRows(bars, h.Periods, 1000, .5)
	if rows[0].y != Label(h.Periods[20].Close, bars[21].Close, .5) {
		t.Fatal("wrong target")
	}
	first := f.Predict(market.Week{Quote: q}, nil, 55)
	q.Close *= .98
	q.Low = min(q.Low, q.Close)
	second := f.Predict(market.Week{Quote: q}, nil, 55)
	if !first.Ready || !second.Ready || first.Prob == second.Prob || !first.Intraday {
		t.Fatal(first, second)
	}
	checkSimplex(t, second.Prob)
	q.At = q.At.Add(30 * time.Minute)
	if f.Matches(q, .5) {
		t.Fatal("model checkpoint did not rotate")
	}
	f, err = TrainForQuote(h, q, .5)
	if err != nil || f.Metrics.Point != 1500 || !f.Matches(q, .5) {
		t.Fatal("daily fallback failed")
	}
	q.At = q.At.Add(-time.Hour)
	f, err = TrainForQuote(h, q, .5)
	if err != nil || f.Metrics.Point != 930 || !f.Predict(market.Week{Quote: q}, nil, 55).Ready {
		t.Fatal("opening fit failed")
	}
}

// TestEmbargo mutates a next-day label which is unresolved at the first
// evaluation checkpoint. It must be excluded even from the training prefix.
func TestEmbargo(t *testing.T) {
	rows := trainingRows(sampleBars(300), .5)
	a := walk(rows, 180, 200, .5)
	rows[179].y = (rows[179].y + 1) % 3
	rows[179].shock -= 1000
	b := walk(rows, 180, 200, .5)
	if !slices.Equal(a, b) {
		t.Fatal("preceding close leaked into intraday evaluation")
	}
	w := choose(a)
	if w[0] < .2 || w[1]+w[2] < .1 || math.Abs(w[0]+w[1]+w[2]+w[3]+w[4]-1) > 1e-9 {
		t.Fatal(w)
	}
}
