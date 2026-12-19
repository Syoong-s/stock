package desk

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/Syoong-s/stock/app/internal/market"
	"github.com/Syoong-s/stock/app/internal/model"
	"github.com/Syoong-s/stock/app/internal/store"
)

type job struct {
	state                 *stock
	initial               *market.Quote
	code                  string
	full, local           bool
	week                  *market.Week
	history               market.History
	fit                   *model.Fit
	fitError, trainedDate string
	lastMinute            time.Time
	band                  float64
}

// loop owns polling. One active batch prevents overlapping refresh storms,
// including after suspend/resume or a flurry of manual refresh commands.
func (s *Service) loop() {
	defer s.wg.Done()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
		s.ensureCalendar()
		s.runBatch(s.plan())
	}
}

// ensureCalendar runs at most once per Beijing date in a running instance.
// It stays offline without subscriptions, during local-only startup and
// whenever the embedded or saved schedule already covers the year.
func (s *Service) ensureCalendar() {
	now := s.now().In(market.Beijing)
	if market.CalendarKnown(now) {
		return
	}
	source, ok := s.feed.(interface {
		Calendar(context.Context, int) (market.Annual, error)
	})
	if !ok {
		return
	}
	date := now.Format(time.DateOnly)
	s.mu.Lock()
	active := !s.closed && s.calendarAttempt != date && s.prefs.Settings.Auto &&
		slices.ContainsFunc(s.prefs.Watch, func(sub Subscription) bool { return !sub.Paused })
	if active {
		s.calendarAttempt = date
	}
	s.mu.Unlock()
	if !active {
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, 4*time.Second)
	defer cancel()
	annual, err := source.Calendar(ctx, now.Year())
	if err == nil && ctx.Err() == nil && annual.Year == now.Year() && market.InstallAnnual(annual) {
		// An unwritable calendar cache does not invalidate verified data.
		_ = s.files.Write("", store.Calendar, annual)
	}
}

// plan snapshots immutable work under the lock. Old local data can train a
// model without network access if automatic updates have been disabled.
func (s *Service) plan() []job {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	now := s.now().In(market.Beijing)
	p := s.prefs.Settings
	var jobs []job
	for _, sub := range s.prefs.Watch {
		st := s.watch[sub.Symbol]
		if st.Paused || st.busy {
			continue
		}
		interval := time.Duration(p.Interval) * time.Second
		if st.failure != "" {
			interval = max(time.Minute, interval)
		}
		due := p.Auto && market.Polling(now) && (now.Sub(st.lastAttempt) >= interval || now.Before(st.lastAttempt))
		local := !st.manual && !due
		if local && (st.week == nil || (st.trainedDate == st.week.Quote.Date && st.week.To == now.Format(time.DateOnly))) {
			continue
		}
		jobs = append(jobs, job{state: st, initial: st.initial, code: st.Symbol, full: st.manual, local: local, week: st.week, history: st.history,
			fit: st.fit, fitError: st.fitError, trainedDate: st.trainedDate, lastMinute: st.lastMinute, band: p.Band})
		st.initial = nil
		st.manual = false
		st.busy = true
		if !local {
			st.lastAttempt = now
		}
	}
	return jobs
}

// runBatch sends one quote request and limits slower per-stock history work
// to three concurrent operations. Later jobs cannot overwrite removed stocks.
func (s *Service) runBatch(jobs []job) {
	if len(jobs) == 0 {
		return
	}
	var symbols []string
	for _, j := range jobs {
		if !j.local && j.initial == nil {
			symbols = append(symbols, j.code)
		}
	}
	var quotes map[string]market.Quote
	var err error
	if len(symbols) > 0 {
		quotes, err = s.feed.Quotes(s.ctx, symbols)
	}
	var group sync.WaitGroup
	limit := make(chan struct{}, 3)
	for _, j := range jobs {
		if s.ctx.Err() != nil {
			break
		}
		q, ok := quotes[j.code]
		if j.local {
			q = j.week.Quote
		} else if j.initial != nil {
			q = *j.initial
		} else if err != nil {
			s.fail(j, err)
			continue
		} else if !ok || q.Symbol != j.code {
			s.fail(j, errors.New("此股票暂时没有可用报价"))
			continue
		}
		// Distinct feed replicas can disagree by seconds at the closing
		// auction. Retain the freshest same-day quote without blocking history.
		if j.week != nil && q.At.Before(j.week.Quote.At) {
			prev := j.week.Quote
			if q.Date != prev.Date || (prev.At.Sub(q.At) > 2*time.Minute && (q.At.Hour() < 15 || q.Close != prev.Close)) {
				s.fail(j, errors.New("行情源时间倒退，已保留较新记录"))
				continue
			}
			q = prev
		}
		limit <- struct{}{}
		group.Add(1)
		go func() {
			defer group.Done()
			defer func() { <-limit }()
			s.collect(j, q)
		}()
	}
	group.Wait()
}

// fail keeps the last readable quote and suppresses stale model directions.
func (s *Service) fail(j job, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.watch[j.code]; !s.closed && st == j.state {
		st.busy = false
		st.failure = err.Error()
		if st.week != nil && st.week.To != s.now().In(market.Beijing).Format(time.DateOnly) {
			w := market.MakeWeek(s.now(), st.week.Quote, st.history, st.week.Minutes, []string{st.failure})
			if s.files.Write(j.code, store.Week, w) == nil {
				st.week = &w
				st.journalProblem = s.files.Observe(&st.journal, w, false) != nil
			}
		}
	}
}

// collect refreshes daily and minute series at independent cadences. It only
// retrains on new history, session rollover or a changed label definition.
func (s *Service) collect(j job, q market.Quote) {
	ctx, cancel := context.WithTimeout(s.ctx, 32*time.Second)
	defer cancel()
	now := s.now().In(market.Beijing)
	if q.At.After(now.Add(2 * time.Minute)) {
		s.fail(j, errors.New("行情时间异常，请检查系统时钟"))
		return
	}
	h := j.history
	var sessions []market.Session
	if j.week != nil {
		sessions = j.week.Minutes
	}
	var warnings []string
	if j.local && j.week != nil {
		warnings = slices.Clone(j.week.Warnings)
	}
	newHistory := false
	needHistory := j.full || len(h.Bars) == 0 || h.Fetched.In(market.Beijing).Format(time.DateOnly) < q.Date ||
		(q.At.Hour() >= 15 && h.Fetched.In(market.Beijing).Hour() < 15)
	if !j.local && needHistory {
		latest, err := s.feed.History(ctx, j.code)
		if err == nil && market.ValidHistory(latest, j.code) && (len(h.Bars) < model.MinBars || len(latest.Bars) >= model.MinBars) {
			latest.Fetched = s.now().In(market.Beijing)
			if len(latest.Periods) == 0 {
				latest.Periods = h.Periods
			}
			h = latest
			newHistory = true
		} else {
			warnings = append(warnings, "日线更新未完成，保留本地历史")
		}
	}
	if !j.local && (j.full || now.Sub(j.lastMinute) >= time.Minute || j.week == nil || q.Date != j.week.Quote.Date) {
		next, err := s.feed.Minutes(ctx, j.code)
		if err == nil && len(next) > 0 {
			sessions = mergeSessions(sessions, next)
			j.lastMinute = now
		} else {
			warnings = append(warnings, "分时更新失败，图中可能包含缓存数据")
		}
	}
	if ctx.Err() != nil && !j.local {
		s.fail(j, errors.New("行情请求超时，请稍后刷新"))
		return
	}
	now = s.now().In(market.Beijing)
	var w market.Week
	if j.local && j.week != nil && j.week.To == now.Format(time.DateOnly) {
		// Offline refitting must leave the actual weekly attachment intact,
		// even if the separate training history is missing or corrupted.
		w = *j.week
	} else {
		w = market.MakeWeek(now, q, h, sessions, warnings)
		if j.local && j.week != nil {
			w.Saved = j.week.Saved
		}
	}
	if newHistory || j.trainedDate != q.Date || (j.fit != nil && !j.fit.Matches(q, j.band)) {
		fit, err := model.TrainForQuote(h, q, j.band)
		j.fit, j.fitError = fit, ""
		if err != nil {
			j.fitError = err.Error()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.watch[j.code]
	if s.closed || st != j.state {
		return
	}
	st.busy = false
	if newHistory && s.files.Write(j.code, store.History, h) != nil {
		st.failure = "日线写入失败，请检查磁盘空间"
		return
	}
	if !j.local || j.week.To != w.To {
		if s.files.Write(j.code, store.Week, w) != nil {
			st.failure = "行情文件写入失败，请检查磁盘空间"
			return
		}
	}
	st.week = &w
	st.journalProblem = s.files.Observe(&st.journal, w, !j.local) != nil
	st.Name = q.Name
	st.history = h
	st.lastMinute = j.lastMinute
	if !j.local {
		st.failure = ""
	}
	if j.band != s.prefs.Settings.Band {
		st.trainedDate = ""
		s.notify()
		return
	}
	st.fit, st.fitError, st.trainedDate = j.fit, j.fitError, q.Date
	if !j.local {
		s.record(st, now)
	}
}

// mergeSessions preserves older dates when a feed returns fewer days after
// a reconnect. A short suffix update must not erase the morning's observations.
func mergeSessions(old, next []market.Session) []market.Session {
	m := map[string]market.Session{}
	for _, s := range old {
		m[s.Date] = s
	}
	for _, s := range next {
		prev := m[s.Date]
		if len(prev.Points) > 0 {
			if len(s.Points) == 0 {
				continue
			}
			if s.Previous <= 0 {
				s.Previous = prev.Previous
			}
			points := make([][]float64, 0, max(len(prev.Points), len(s.Points)))
			a, b := prev.Points, s.Points
			for len(a) > 0 && len(b) > 0 {
				if a[0][0] < b[0][0] {
					points = append(points, a[0])
					a = a[1:]
				} else {
					if a[0][0] == b[0][0] {
						a = a[1:]
					}
					points = append(points, b[0])
					b = b[1:]
				}
			}
			s.Points = append(append(points, a...), b...)
			if len(s.Points) > 400 {
				continue
			}
		}
		m[s.Date] = s
	}
	out := make([]market.Session, 0, len(m))
	for _, s := range m {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b market.Session) int { return cmp.Compare(a.Date, b.Date) })
	return out
}
