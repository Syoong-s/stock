package model

import (
	"math"
	"time"

	"github.com/Syoong-s/stock/app/internal/market"
)

// tradingPoint chooses the nearest historical checkpoint, skipping lunch.
// Live values always come from the current quote, never from a later print.
func tradingPoint(at time.Time) int {
	t := at.In(market.Beijing)
	m := t.Hour()*60 + t.Minute()
	elapsed := max(0, min(120, m-570)) + max(0, min(120, m-780))
	return [...]int{930, 1000, 1030, 1100, 1130, 1330, 1400, 1430, 1500}[(elapsed+15)/30]
}

// observation replaces the day under study with just its observed prefix.
// The adjustment ratio uses the opening price, not a later closing price.
// Non-contiguous prefixes are excluded instead of interpolating future data.
func observation(b market.Bar, periods []market.HalfHour, point int) (market.Bar, bool) {
	if point == 930 {
		return market.Bar{Date: b.Date, Open: b.Open, High: b.Open, Low: b.Open, Close: b.Open}, true
	}
	if len(periods) == 0 || periods[0].Open <= 0 {
		return market.Bar{}, false
	}
	ratio := b.Open / periods[0].Open
	out := market.Bar{Date: b.Date, Open: b.Open, Low: b.Open, High: b.Open}
	for i, end := range [...]int{1000, 1030, 1100, 1130, 1330, 1400, 1430} {
		if i >= len(periods) || periods[i].End != end || periods[i].Date != b.Date || !periods[i].Valid() {
			return market.Bar{}, false
		}
		p := periods[i]
		out.High = max(out.High, p.High*ratio)
		out.Low = min(out.Low, p.Low*ratio)
		out.Close = p.Close * ratio
		out.Volume += p.Volume
		if end == point {
			return out, out.Valid() && out.Volume > 0 && !math.IsInf(ratio, 0)
		}
	}
	return market.Bar{}, false
}

// matchedRows labels a price at a historical checkpoint with the following
// session's close. Each trading day supplies at most one example, even
// though several hundred thousand minute observations can underlie the data.
func matchedRows(bars []market.Bar, periods []market.HalfHour, point int, band float64) []sample {
	byDate := make(map[string][]market.HalfHour, len(periods)/8)
	for _, p := range periods {
		byDate[p.Date] = append(byDate[p.Date], p)
	}
	out := make([]sample, 0, len(bars))
	var window [lookback + 1]market.Bar
	for i := lookback; i+1 < len(bars); i++ {
		b, ok := observation(bars[i], byDate[bars[i].Date], point)
		if !ok {
			continue
		}
		copy(window[:lookback], bars[i-lookback:i])
		window[lookback] = b
		out = append(out, labeled(window[:], bars[i+1].Close, band))
	}
	return out
}

// TrainForQuote uses time-matched observations whenever enough dates exist.
// An unavailable auxiliary data source falls back to the validated daily fit.
func TrainForQuote(history market.History, quote market.Quote, band float64) (*Fit, error) {
	return fitAt(history.Bars, history.Periods, quote.Date, band, tradingPoint(quote.At))
}

// Matches avoids refitting on every tick. A missing intraday history also
// remembers the requested checkpoint until the next refresh or transition.
func (f *Fit) Matches(quote market.Quote, band float64) bool {
	return f != nil && f.Band == band && f.requestedPoint == tradingPoint(quote.At)
}
