package model

import (
	"math"
	"slices"

	"github.com/Syoong-s/stock/app/internal/market"
)

// Evidence is the bounded quantitative portion of a cloud report. The first
// four fields describe external facts, not a restatement of price momentum.
type Evidence struct {
	Company    float64 `json:"company"`
	Group      float64 `json:"group"`
	Industry   float64 `json:"industry"`
	Market     float64 `json:"market"`
	Surprise   float64 `json:"surprise"`
	PricedIn   float64 `json:"pricedIn"`
	Confidence float64 `json:"confidence"`
	Risk       float64 `json:"risk"`
}

// Context ties a report to its original quote and an independently measured
// history. These values are derived locally, never accepted from AI output.
type Context struct {
	Evidence
	Reference    float64
	SourceWeight float64
	Remaining    float64
	Audit        Audit
}

type Audit struct {
	Days     int     `json:"days"`
	Local    float64 `json:"local"`
	Combined float64 `json:"combined"`
}

// Reliability reduces reliance on a consistently detrimental news overlay.
// Only resolved predictions from distinct session dates enter this audit.
func (a Audit) Reliability() float64 {
	if a.Days < 10 || a.Combined <= a.Local {
		return 1
	}
	return 1 / (1 + 50*(a.Combined-a.Local))
}

type Trend struct {
	FiveDay      float64 `json:"fiveDay"`
	TwentyDay    float64 `json:"twentyDay"`
	Volatility   float64 `json:"volatility"`
	VolumeRatio  float64 `json:"volumeRatio"`
	VWAPDistance float64 `json:"vwapDistance"`
	VolumePeers  int     `json:"volumePeers"`
}

// volumeAtClose estimates the remaining volume using the median observed
// fraction at the same minute in previous sessions, falling back to clock
// time. The unobserved portion is shrunk to the prior 20-day mean.
func volumeAtClose(w market.Week, history []market.Bar) (float64, int) {
	q := w.Quote
	t := q.At.In(market.Beijing)
	m := t.Hour()*60 + t.Minute()
	if m >= 900 {
		return q.Volume, 0
	}
	elapsed := max(0, min(120, m-570)) + max(0, min(120, m-780))
	fraction := float64(elapsed) / 240
	hhmm := float64(t.Hour()*100 + t.Minute())
	var observed []float64
	for _, session := range w.Minutes {
		if session.Date >= q.Date {
			continue
		}
		at, final := 0.0, 0.0
		for _, p := range session.Points {
			if p[0] <= hhmm {
				at = p[2]
			}
			if p[0] == 1500 {
				final = p[2]
				break
			}
		}
		if at > 0 && final >= at {
			observed = append(observed, at/final)
		}
	}
	if len(observed) >= 2 {
		slices.Sort(observed)
		fraction = (observed[(len(observed)-1)/2] + observed[len(observed)/2]) / 2
	}
	mean := 0.0
	for _, b := range history {
		mean += b.Volume / float64(len(history))
	}
	return q.Volume + (1-fraction)*mean, len(observed)
}

// technical produces inspectable diagnostics from the exact model window.
func technical(x vector, bars []market.Bar, q market.Quote, peers int, projected float64) Trend {
	n := len(bars)
	meanVolume := 0.0
	for _, b := range bars {
		meanVolume += b.Volume / float64(n)
	}
	trend := Trend{FiveDay: 100 * (q.Close/bars[n-5].Close - 1), TwentyDay: 100 * math.Expm1(x[3]),
		Volatility: 100 * x[8], VolumeRatio: projected / meanVolume, VolumePeers: peers}
	if q.Amount > 0 && q.Volume > 0 {
		trend.VWAPDistance = 100 * (q.Close*q.Volume/q.Amount - 1)
	}
	return trend
}

// combine discounts stale, already reflected, poorly supported or conflicting
// evidence. It never fabricates an independently trained AI probability.
func combine(out *Forecast, c *Context, q market.Quote) {
	if c == nil || c.Remaining <= 0 || c.Reference <= 0 || c.SourceWeight <= 0 {
		return
	}
	vol := max(0.5, out.Trend.Volatility)
	out.SinceReport = 100 * (q.Close/c.Reference - 1)
	move := math.Abs(out.SinceReport) / vol
	out.Audit = c.Audit
	if move >= 1.5 {
		out.FusionNote = "报价相对研报基准变化过大，已停用旧研报"
		out.Diverged = true
		return
	}
	out.AI = true
	drivers := 0.45*c.Company + 0.15*c.Group + 0.25*c.Industry + 0.15*c.Market
	news := 0.6*drivers + 0.4*c.Surprise
	quality := c.Confidence * (1 - c.Risk) * (1 - c.PricedIn) * c.Remaining * c.SourceWeight * c.Audit.Reliability()
	quality *= 1 - move/1.5
	localDirection := out.Local[0] - out.Local[2]
	switch {
	case news*localDirection < 0 && math.Abs(localDirection) > 0.08 && math.Abs(news) > 0.2 && c.Confidence >= 0.5 && c.PricedIn < 0.8:
		quality *= 0.25
		out.Conflict = true
		out.FusionNote = "云端预期与量价方向冲突，已降低影响并观望"
	case c.PricedIn >= 0.7:
		out.FusionNote = "消息可能已反映在价格中，降低重复计入的影响"
	case c.Risk >= 0.8:
		out.FusionNote = "事件风险较高，暂停方向判断"
	case c.Audit.Reliability() < 1:
		out.FusionNote = "历史记录显示融合效果偏弱，已降低云端权重"
	case c.SourceWeight < 1:
		out.FusionNote = "独立来源有限，已降低云端权重"
	default:
		out.FusionNote = "已按证据质量、有效期和价格变化调整"
	}
	delta := 0.05 * news * max(0, min(1, quality))
	out.Shift = min(out.Local[2]*0.8, 0.05, max(-out.Local[0]*0.8, -0.05, delta))
	out.Prob[0] += out.Shift
	out.Prob[2] -= out.Shift
}
