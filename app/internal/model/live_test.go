package model_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Syoong-s/stock/app/internal/market"
	"github.com/Syoong-s/stock/app/internal/model"
)

// TestLiveFeed is a small opt-in compatibility check, never an accuracy claim.
func TestLiveFeed(t *testing.T) {
	if os.Getenv("GUANWEI_LIVE") != "1" {
		t.Skip("set GUANWEI_LIVE=1 to contact the public feeds")
	}
	client := market.NewFeed()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	symbols := []string{"sh600519", "sz000001", "bj920001", "sh688981", "sh601318", "sz002594", "sz300750", "sh688041"}
	quotes, err := client.Quotes(ctx, symbols)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range symbols {
		t.Run(s, func(t *testing.T) {
			q, ok := quotes[s]
			if !ok || !q.Valid() {
				t.Fatal("no valid quote")
			}
			h, err := client.History(ctx, s)
			if err != nil || !market.ValidHistory(h, s) {
				t.Fatalf("history %v", err)
			}
			m, err := client.Minutes(ctx, s)
			if err != nil || len(m) == 0 {
				t.Fatalf("minutes %v", err)
			}
			w := market.MakeWeek(time.Now(), q, h, m, nil)
			if err := market.ValidateWeek(w, s); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			f, err := model.Train(h.Bars, q.Date, 0.5)
			if err != nil {
				t.Fatal(err)
			}
			out := f.Predict(w, nil, 55)
			t.Logf("%s %s, adjusted=%v, history=%d, week=%d/%d dates, samples=%d, validation=%d, Brier=%.5f/%.5f, weights=%v, CPU elapsed=%s, warnings=%v", s, q.Date, h.Adjusted, len(h.Bars), len(w.Daily), len(w.Minutes), f.Metrics.Samples, f.Metrics.Tested, f.Metrics.Brier, f.Metrics.Baseline, f.Metrics.Weights, time.Since(start), w.Warnings)
			if !out.Ready {
				t.Error(out.Reason)
			}
			// Exercise a second fit at an earlier clock time. Only the
			// historical validation metrics are reported for this checkpoint.
			morning := q
			morning.At = time.Date(q.At.Year(), q.At.Month(), q.At.Day(), 10, 30, 0, 0, market.Beijing)
			intraday, err := model.TrainForQuote(h, morning, .5)
			if err != nil {
				t.Fatal(err)
			}
			mx := intraday.Metrics
			t.Logf("half-hour bars=%d, checkpoint=%d, samples=%d, validation=%d, Brier=%.5f/%.5f, weights=%v", len(h.Periods), mx.Point, mx.Samples, mx.Tested, mx.Brier, mx.Baseline, mx.Weights)
		})
	}
}
