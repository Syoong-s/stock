package desk

import (
	"slices"
	"strings"
	"time"

	"github.com/Syoong-s/stock/app/internal/market"
	"github.com/Syoong-s/stock/app/internal/model"
	"github.com/Syoong-s/stock/app/internal/store"
)

// researchLife binds the paid assessment to its original forecast horizon.
// A pre-open report for yesterday's close cannot shift the next day's target
// after the first print, even if its time-to-live has not expired.
func (st *stock) researchLife(now time.Time, p Settings) float64 {
	if st.report == nil || st.week == nil || st.week.Quote.At.Before(st.report.QuoteAt) ||
		st.week.Quote.Date != st.report.QuoteAt.In(market.Beijing).Format(time.DateOnly) {
		return 0
	}
	return st.report.Remaining(now, p.AI, p.Hours)
}

// forecast must run with the service lock held. Expiry and quote freshness
// are recomputed at read time, so sleeping machines cannot show old signals.
func (s *Service) forecast(st *stock, now time.Time) model.Forecast {
	if st.Paused {
		return model.Unavailable("此订阅已暂停")
	}
	if st.failure != "" {
		return model.Unavailable(st.failure)
	}
	if st.week == nil {
		return model.Unavailable("正在获取行情")
	}
	if issue := market.Freshness(now, st.week.Quote); issue != "" {
		return model.Unavailable(issue)
	}
	if st.fitError != "" {
		return model.Unavailable(st.fitError)
	}
	if st.fit == nil {
		return model.Unavailable("正在准备历史样本")
	}
	p := s.prefs.Settings
	remaining := st.researchLife(now, p)
	var e *model.Context
	if remaining > 0 && !st.LocalOnly {
		e = &model.Context{Evidence: st.report.Findings.Evidence, Reference: st.report.Reference, Remaining: remaining, SourceWeight: st.report.SourceWeight(), Audit: audit(st.log, p)}
	}
	out := st.fit.Predict(*st.week, e, p.Threshold)
	if st.LocalOnly && st.report != nil {
		out.FusionNote = "这只股票已关闭 AI 修正，当前只使用本地量价"
	} else if st.report != nil && st.week.Quote.Date != st.report.QuoteAt.In(market.Beijing).Format(time.DateOnly) {
		out.FusionNote = "报价日已改变，旧研究仅供回顾"
	}
	return out
}

// nextClose resolves only the trading date immediately following the quote.
// The latest raw daily bar may be a morning snapshot. At the closing auction
// the verified quote supersedes that bar, even if history has not rolled yet.
func nextClose(date string, q market.Quote, raw []market.Bar) (market.Bar, bool) {
	if date >= q.Date {
		return market.Bar{}, false
	}
	target := market.NextSession(date)
	if target == "" {
		// Without a holiday table prefer successive observed sessions.
		i, found := slices.BinarySearchFunc(raw, date, func(b market.Bar, d string) int { return strings.Compare(b.Date, d) })
		if !found || i+1 >= len(raw) {
			return market.Bar{}, false
		}
		target = raw[i+1].Date
	}
	if target > q.Date {
		return market.Bar{}, false
	}
	if target == q.Date {
		return q.Bar, q.At.In(market.Beijing).Hour() >= 15 && q.Valid() && q.Volume > 0
	}
	i, found := slices.BinarySearchFunc(raw, target, func(b market.Bar, d string) int { return strings.Compare(b.Date, d) })
	if !found || raw[i].Volume <= 0 {
		return market.Bar{}, false
	}
	return raw[i], true
}

// record keeps one observation per five-minute bucket, plus action changes
// and new AI results. Resolution uses actual next-session raw closing prices.
func (s *Service) record(st *stock, now time.Time) {
	if st.week == nil {
		return
	}
	entries := st.log
	changed := false
	q := st.week.Quote
	for i, item := range entries {
		if item.Outcome != nil || item.Price <= 0 {
			continue
		}
		date := item.QuoteAt.In(market.Beijing).Format(time.DateOnly)
		if next, ok := nextClose(date, q, st.history.Raw); ok {
			if !changed {
				entries = slices.Clone(entries)
			}
			entries[i].Outcome = &Outcome{Date: next.Date, Change: 100 * (next.Close/item.Price - 1)}
			changed = true
		}
	}
	// The current close may just have resolved an additional audit day.
	// Use that information in the log and UI at the same time.
	current := *st
	current.log = entries
	f := s.forecast(&current, now)
	if f.Ready {
		item := Entry{Local: f.Local, At: now, QuoteAt: q.At, Price: q.Close, Action: f.Action, Prob: f.Prob, AI: f.AI, Shift: f.Shift, Band: f.Band}
		if item.AI {
			item.ResearchModel = s.prefs.Settings.AI.Provider + "/" + s.prefs.Settings.AI.Model
		}
		add := true
		if n := len(entries); n > 0 {
			last := entries[n-1]
			add = !last.QuoteAt.Truncate(5*time.Minute).Equal(q.At.Truncate(5*time.Minute)) || last.Action != item.Action ||
				last.AI != item.AI || last.Band != item.Band || (item.AI && st.report != nil && st.report.Created.After(last.At))
		}
		if add {
			entries = append(entries[:len(entries):len(entries)], item)
			changed = true
		}
	}
	if !changed {
		return
	}
	if len(entries) > MaxLog {
		entries = entries[len(entries)-MaxLog:]
	}
	if s.files.Write(st.Symbol, store.Log, entries) != nil {
		st.failure = "预测记录未能写入，请检查磁盘空间"
		return
	}
	st.log = entries
}

// summary downsamples a session for the watchlist sparkline.
func summary(st *stock, now time.Time) Summary {
	out := Summary{Subscription: st.Subscription, Busy: st.busy || st.manual, Researching: st.cancelResearch != nil,
		Error: st.failure, AIError: st.aiError, Spark: []float64{}}
	if st.week == nil {
		return out
	}
	q := st.week.Quote
	out.Last = q.Close
	out.Change = q.Change()
	out.Stale = st.failure != "" || market.Freshness(now, q) != ""
	for _, session := range st.week.Minutes {
		if session.Date != q.Date {
			continue
		}
		step := max(1, len(session.Points)/36)
		for i := 0; i < len(session.Points); i += step {
			out.Spark = append(out.Spark, session.Points[i][1])
		}
	}
	if len(out.Spark) > 0 {
		out.Spark = append(out.Spark, q.Close)
	}
	return out
}

// Snapshot returns immutable, presentation-safe structures. JSON encoding
// after unlocking is safe because workers replace rather than mutate them.
func (s *Service) Snapshot(symbol string) Board {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().In(market.Beijing)
	p := s.prefs.Settings
	out := Board{Version: Version, Now: now, Phase: market.Phase(now), CalendarKnown: market.CalendarKnown(now),
		Root: s.files.Root, Settings: p, KeySet: s.prefs.Secret != "", Watch: []Summary{}, Problem: s.problem}
	if s.watch[symbol] == nil && len(s.prefs.Watch) > 0 {
		symbol = s.prefs.Watch[0].Symbol
	}
	for _, sub := range s.prefs.Watch {
		st := s.watch[sub.Symbol]
		item := summary(st, now)
		out.Watch = append(out.Watch, item)
		if sub.Symbol != symbol {
			continue
		}
		bars := st.history.Bars
		if st.week != nil {
			q := st.week.Quote
			bars = market.FilterBefore(bars, q.Date)
			bars = bars[max(0, len(bars)-249):]
			if q.Valid() && q.Volume > 0 {
				bars = append(bars[:len(bars):len(bars)], q.Bar)
			}
		}
		log := st.log[max(0, len(st.log)-200):]
		out.Detail = &Detail{Summary: item, Week: st.week, Bars: bars, Adjusted: st.history.Adjusted, Source: st.history.Source,
			Observed: st.journal.Count, JournalProblem: st.journalProblem,
			Forecast: s.forecast(st, now), Report: st.report, Remaining: st.researchLife(now, p), Log: log}
	}
	return out
}

// audit compares the last resolved AI forecast per trading date against its
// matched price-only forecast. Repeated intraday observations get no extra vote.
func audit(log []Entry, p Settings) model.Audit {
	var a model.Audit
	seen := map[string]bool{}
	for i := len(log) - 1; i >= 0; i-- {
		item := log[i]
		if !item.AI || item.Outcome == nil || item.Band != p.Band || item.ResearchModel != p.AI.Provider+"/"+p.AI.Model {
			continue
		}
		date := item.QuoteAt.In(market.Beijing).Format(time.DateOnly)
		if seen[date] {
			continue
		}
		seen[date] = true
		label := model.Label(100, 100+item.Outcome.Change, item.Band)
		a.Local += model.Brier(item.Local, label)
		a.Combined += model.Brier(item.Prob, label)
		a.Days++
	}
	if a.Days > 0 {
		a.Local /= float64(a.Days)
		a.Combined /= float64(a.Days)
	}
	return a
}
