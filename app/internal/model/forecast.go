package model

import (
	"errors"
	"math"
	"slices"
	"time"

	"github.com/Syoong-s/stock/app/internal/market"
)

type Metrics struct {
	Point    int          `json:"point"`
	Samples  int          `json:"samples"`
	Tested   int          `json:"tested"`
	From     string       `json:"from"`
	To       string       `json:"to"`
	Brier    float64      `json:"brier"`
	Baseline float64      `json:"baseline"`
	Accuracy float64      `json:"accuracy"`
	Weights  blendWeights `json:"weights"`
}

type Fit struct {
	requestedPoint int
	bars           []market.Bar
	learner        *learner
	Metrics        Metrics
	Band           float64
}

// Train reserves the newest 60–120 examples for an untouched evaluation.
// Only completed bars strictly before the quote date are eligible.
func Train(history []market.Bar, quoteDate string, band float64) (*Fit, error) {
	return fitAt(history, nil, quoteDate, band, 1500)
}

// fitAt keeps the tuning, evaluation and refit stages identical across
// intraday and daily observations. No checkpoint is elected on test scores.
func fitAt(history []market.Bar, periods []market.HalfHour, quoteDate string, band float64, point int) (*Fit, error) {
	bars := market.FilterBefore(history, quoteDate)
	if len(bars) < MinBars {
		return nil, errors.New("至少需要 221 个已完成交易日，当前只展示行情")
	}
	if band <= 0 || band > 5 {
		return nil, errors.New("概率区间无效")
	}
	for i, b := range bars {
		if !b.Valid() || b.Volume <= 0 || (i > 0 && b.Date <= bars[i-1].Date) {
			return nil, errors.New("训练日线异常，暂不计算")
		}
	}
	requested := point
	var rows []sample
	if point != 1500 {
		rows = matchedRows(bars, periods, point, band)
	}
	if len(rows) < MinBars-lookback-1 || rows[len(rows)-1].date != bars[len(bars)-2].Date {
		rows = trainingRows(bars, band)
		point = 1500
	}
	n := len(rows)
	testSize := min(120, n*3/10)
	testStart := n - testSize
	tuneSize := min(100, n/5)
	// Embargo the final tuning target. Its next-day close might not be
	// observable at the first test checkpoint.
	weights := choose(walk(rows, testStart-tuneSize-1, testStart-1, band))
	metrics := Metrics{Point: point, Samples: n, Tested: testSize, From: rows[testStart].date, To: rows[n-1].date, Weights: weights}
	for _, t := range walk(rows, testStart, n, band) {
		p := t.estimates.mix(weights)
		metrics.Brier += Brier(p, t.y) / float64(testSize)
		metrics.Baseline += Brier(t.estimates[0], t.y) / float64(testSize)
		if Winner(p) == t.y {
			metrics.Accuracy += 1 / float64(testSize)
		}
	}
	return &Fit{requestedPoint: requested, bars: slices.Clone(bars[len(bars)-lookback:]), learner: train(rows), Metrics: metrics, Band: band}, nil
}

type Forecast struct {
	Trend       Trend   `json:"trend"`
	Audit       Audit   `json:"audit"`
	SinceReport float64 `json:"sinceReport"`
	FusionNote  string  `json:"fusionNote"`
	Conflict    bool    `json:"conflict"`
	Diverged    bool    `json:"diverged"`

	Ready      bool      `json:"ready"`
	TargetDate string    `json:"targetDate"`
	Action     string    `json:"action"`
	Reason     string    `json:"reason"`
	Prob       Prob      `json:"prob"`
	Local      Prob      `json:"local"`
	Shift      float64   `json:"shift"`
	AI         bool      `json:"ai"`
	Intraday   bool      `json:"intraday"`
	Band       float64   `json:"band"`
	Metrics    *Metrics  `json:"metrics,omitempty"`
	At         time.Time `json:"at"`
}

// Unavailable suppresses numerical signals on bad or stale observations.
func Unavailable(reason string) Forecast { return Forecast{Action: "暂不判断", Reason: reason} }

// Predict incorporates the current week's last quote and validated research.
// A discontinuity from the latest historical close requires a new history.
func (f *Fit) Predict(week market.Week, e *Context, threshold int) Forecast {
	q := week.Quote
	if !q.Valid() || q.Previous <= 0 || q.Volume <= 0 {
		return Unavailable("缺少有效成交")
	}
	last := f.bars[len(f.bars)-1]
	day, err := time.ParseInLocation(time.DateOnly, q.Date, market.Beijing)
	if err != nil || last.Date >= q.Date || day.Sub(mustDate(last.Date)) > 15*24*time.Hour {
		return Unavailable("日线与最新报价不连续，请刷新行情")
	}
	if math.Abs(last.Close-q.Previous) > max(0.015, q.Previous*0.002) {
		return Unavailable("昨收与日线不一致，可能遇到除权或数据缺失")
	}
	current := q.Bar
	projected, peers := volumeAtClose(week, f.bars)
	switch f.Metrics.Point {
	case 1500:
		current.Volume = projected
	case 930:
		current.Volume = 0 // opening-auction history has no reliable volume
	}
	x := features(append(f.bars[:len(f.bars):len(f.bars)], current))
	p := f.learner.estimate(x, f.Band).mix(f.Metrics.Weights)
	out := Forecast{Ready: true, TargetDate: market.NextSession(q.Date), Local: p, Prob: p, Band: f.Band, At: q.At, Intraday: q.At.In(market.Beijing).Hour() < 15, Metrics: &f.Metrics}
	out.Trend = technical(x, f.bars, q, peers, projected)
	combine(&out, e, q)
	out.Action, out.Reason = decision(out, threshold, q, e)
	return out
}

// mustDate converts an already validated ISO session date.
func mustDate(s string) time.Time {
	d, _ := time.ParseInLocation(time.DateOnly, s, market.Beijing)
	return d
}

// decision abstains if the holdout did not improve on historical frequencies,
// confidence is weak, prices are locked, or the news signals extreme risk.
func decision(f Forecast, threshold int, q market.Quote, e *Context) (string, string) {
	switch {
	case f.Metrics.Brier >= f.Metrics.Baseline-1e-6:
		return "观望", "近期滚动验证未优于历史频率，暂不发出方向信号"
	case f.Conflict || f.Diverged:
		return "观望", f.FusionNote
	case f.AI && e != nil && e.Risk >= 0.8:
		return "观望", "联网研究提示事件风险较高"
	case (q.LimitUp > 0 && q.Close >= q.LimitUp) || (q.LimitDown > 0 && q.Close <= q.LimitDown):
		return "观望", "价格已触及涨跌停，成交存在不确定性"
	}
	winner := Winner(f.Prob)
	if winner == 1 || f.Prob[winner] < float64(threshold)/100 || winner != Winner(f.Local) {
		return "观望", "方向概率未达到阈值，或本地与综合方向不一致"
	}
	if winner == 0 {
		return "买入倾向", "上涨概率达到阈值，仅作研究参考"
	}
	return "卖出倾向", "下跌概率达到阈值，仅作研究参考"
}
