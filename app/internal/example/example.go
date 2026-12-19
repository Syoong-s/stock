// Package example generates fictional quotes using a deterministic process.
// It makes no network calls and is never used to fill gaps in real market data.
package example

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"time"

	"github.com/Syoong-s/stock/app/internal/market"
	"github.com/Syoong-s/stock/app/internal/model"
	"github.com/Syoong-s/stock/app/internal/research"
)

var Symbols = []string{"sh60X001", "sz30X002", "sh68X003", "bj92X004", "sz00X005"}

// Clock is a fixed session in a calendar-covered year, independent of today.
func Clock() time.Time { return time.Date(2026, 12, 18, 14, 36, 0, 0, market.Beijing) }

type Data struct {
	Quote   market.Quote
	Bars    []market.Bar
	Minutes []market.Session
}

// round expresses simulated prices with a one-cent tick.
func round(x float64) float64 { return math.Round(x*100) / 100 }

// Generate synthesizes coherent OHLC, intraday prices and cumulative volumes.
// The final candle is formed from the intraday path rather than vice versa.
func Generate(symbol string) Data {
	id := int(symbol[len(symbol)-1]-'0') % 5
	rng := rand.New(rand.NewPCG(uint64(123+id*11), 912))
	names := []string{"江岚银行", "云川科技", "星桐能源", "明屿电子", "远舟新材"}
	levels := []float64{16.42, 86.35, 153.65, 42.73, 28.54}
	changes := []float64{0.0061, 0.0238, -0.0136, 0.0089, -0.0225}
	close := levels[id]
	now := Clock()
	dates := make([]string, 501)
	for i, t := len(dates)-1, now; i >= 0; t = t.AddDate(0, 0, -1) {
		if market.TradingDay(t) {
			dates[i] = t.Format(time.DateOnly)
			i--
		}
	}
	bars := make([]market.Bar, len(dates))
	previous := round(close / (1 + changes[id]))
	end := previous
	for i := len(bars) - 2; i >= 0; i-- {
		open := round(end * math.Exp(0.015*rng.NormFloat64()-0.001))
		vol := math.Round(8e6 * math.Exp(0.28*rng.NormFloat64()))
		bars[i] = market.Bar{Date: dates[i], Open: open, High: round(max(open, end) * (1 + 0.012*rng.Float64())),
			Low: round(min(open, end) * (1 - 0.011*rng.Float64())), Close: end, Volume: vol, Amount: round(vol * (open + end) / 2)}
		end = round(open * math.Exp(0.006*rng.NormFloat64()))
	}
	bars[len(bars)-1] = market.Bar{Date: dates[len(dates)-1], Open: round(previous * 1.0025), Close: close, Volume: 12581300}
	var sessions []market.Session
	for i := len(bars) - 5; i < len(bars); i++ {
		b := &bars[i]
		s := market.Session{Date: b.Date, Previous: bars[i-1].Close}
		n := 242
		if i == len(bars)-1 {
			n = 218
		}
		path := make([]float64, n)
		for j := 1; j < n; j++ {
			path[j] = path[j-1] + rng.NormFloat64()*0.0012
		}
		b.High, b.Low = b.Open, b.Open
		var volume, amount float64
		baseVol := b.Volume
		for j := 0; j < n; j++ {
			progress := float64(j) / float64(n-1)
			price := round(b.Open + (b.Close-b.Open)*progress + b.Open*(path[j]-path[n-1]*progress+0.004*math.Sin(progress*math.Pi*4)))
			m := 570 + j
			if j >= 121 {
				m = 780 + j - 121
			}
			v := math.Round(baseVol / float64(n) * (0.35 + rng.Float64() + 2*math.Exp(-progress*12) + math.Pow(progress, 8)))
			volume += v
			amount += price * v
			b.High = max(b.High, price)
			b.Low = min(b.Low, price)
			s.Points = append(s.Points, []float64{float64((m/60)*100 + m%60), price, volume, round(amount)})
		}
		b.Volume = volume
		b.Amount = round(amount)
		sessions = append(sessions, s)
	}
	q := market.Quote{Symbol: symbol, Name: names[id], At: now, Previous: previous, Bar: bars[len(bars)-1], Turnover: 2.68, PE: 32.7, PB: 4.89, Capital: 1562.8}
	for j := 0; j < 5; j++ {
		q.Bids[j] = market.Level{Price: round(q.Close - float64(j+1)*0.01), Lots: float64(30 + rng.IntN(400))}
		q.Asks[j] = market.Level{Price: round(q.Close + float64(j+1)*0.01), Lots: float64(30 + rng.IntN(400))}
	}
	return Data{Quote: q, Bars: bars, Minutes: sessions}
}

// History returns the same DTO as an actual provider, clearly marked.
func (d Data) History() market.History {
	return market.History{Symbol: d.Quote.Symbol, Source: "合成数据", Adjusted: false, Fetched: Clock(), Bars: d.Bars, Raw: d.Bars[len(d.Bars)-15:], RawSource: "合成数据"}
}

// Report is a static teaching example; no live news or security is described.
func Report(symbol string, c research.Config, price float64) research.Report {
	at := Clock().Add(-90 * time.Minute)
	return research.Report{Config: c, Reference: price, Created: at, Expires: at.Add(6 * time.Hour), QuoteAt: at,
		Findings: research.Findings{Symbol: symbol,
			Summary:      "示例企业披露新增订单，需求预期有所改善。行业竞争仍然激烈，新增订单能否转化为利润还有待观察。",
			CompanyView:  "订单规模高于此前预期，交付进度与客户回款仍需核实。",
			GroupView:    "示例集团未披露新的资本运作，暂不给予方向权重。",
			IndustryView: "下游补库带动需求回暖，但同行扩产可能压低售价。",
			MarketView:   "市场风险偏好略有回升，板块间表现分化。",
			Catalyst:     "若交付如期推进，收入预期可能上调。部分乐观预期或已被价格消化。",
			RiskNote:     "原材料涨价、订单延期和竞争加剧都可能挤压毛利。",
			Uncertainty:  "订单金额与利润率不能直接画等号。以上为虚构教学情景。",
			Invalidation: "出现交付延期、订单取消或成本显著上升时应重新核查。", ValidHours: 6,
			Evidence: model.Evidence{Company: 0.72, Group: 0, Industry: 0.35, Market: 0.18, Surprise: 0.7, PricedIn: 0.32, Confidence: 0.84, Risk: 0.21}},
		Sources: []research.Source{{Title: "示例公告", URL: "https://example.org/"}, {Title: "示例行业报告", URL: "https://example.com/"}}}
}

// Feed is used exclusively by the development preview and tests.
type Feed struct{}

// Quotes resolves test codes into deterministic fictitious records.
func (Feed) Quotes(_ context.Context, codes []string) (map[string]market.Quote, error) {
	out := map[string]market.Quote{}
	for _, code := range codes {
		if code == "sh600999" {
			return nil, errors.New("演示行情暂时不可用")
		}
		out[code] = Generate(code).Quote
	}
	return out, nil
}

// Minutes returns synthetic minute series without accessing the Internet.
func (Feed) Minutes(_ context.Context, s string) ([]market.Session, error) {
	return Generate(s).Minutes, nil
}

// History generates a fixed-size series for both rolling and training tests.
func (Feed) History(_ context.Context, s string) (market.History, error) {
	return Generate(s).History(), nil
}
