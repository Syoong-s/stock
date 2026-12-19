package desk

import (
	"sync"
	"time"

	"github.com/Syoong-s/stock/app/internal/example"
	"github.com/Syoong-s/stock/app/internal/market"
	"github.com/Syoong-s/stock/app/internal/model"
)

var sampleOnce sync.Once
var sampleService *Service

// buildSample constructs a read-only workspace with no files, keys or network.
func buildSample() {
	s := &Service{now: example.Clock, watch: map[string]*stock{}, prefs: preferences{Settings: Defaults()}}
	for _, code := range example.Symbols {
		d := example.Generate(code)
		h := d.History()
		q := d.Quote
		sub := Subscription{Symbol: code, Name: q.Name}
		w := market.MakeWeek(example.Clock(), q, h, d.Minutes, nil)
		w.QuoteSource = "合成数据"
		w.MinuteSource = "合成数据"
		report := example.Report(code, s.prefs.Settings.AI, d.Minutes[4].Points[127][1])
		fit, _ := model.Train(h.Bars, q.Date, s.prefs.Settings.Band)
		st := &stock{Subscription: sub, history: h, week: &w, report: &report, fit: fit}
		s.prefs.Watch = append(s.prefs.Watch, sub)
		s.watch[code] = st
		// Replay the example minute series with a monotone session high/low.
		high, low := q.Open, q.Open
		for i, p := range d.Minutes[4].Points {
			high = max(high, p[1])
			low = min(low, p[1])
			if i%5 != 0 && i != len(d.Minutes[4].Points)-1 {
				continue
			}
			m := int(p[0])
			now := time.Date(2026, 12, 18, m/100, m%100, 0, 0, market.Beijing)
			v := q
			v.At, v.Close, v.High, v.Low, v.Volume, v.Amount = now, p[1], high, low, p[2], p[3]
			w.Quote = v
			f := s.forecast(st, now)
			if f.Ready {
				st.log = append(st.log, Entry{At: now, QuoteAt: now, Price: v.Close, Action: f.Action, Prob: f.Prob, Local: f.Local, Shift: f.Shift, AI: f.AI, Band: f.Band})
			}
		}
		w.Quote = q
	}
	sampleService = s
}

// Example provides an isolated teaching view. The nonnumeric demo tickers
// are intentionally rejected by the real subscription and storage layers.
func (s *Service) Example(symbol string) Board {
	sampleOnce.Do(buildSample)
	b := sampleService.Snapshot(symbol)
	s.mu.Lock()
	defer s.mu.Unlock()
	b.Demo = true
	b.Root = s.files.Root
	b.KeySet = s.prefs.Secret != ""
	b.Settings = s.prefs.Settings
	return b
}
