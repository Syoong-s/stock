package desk

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Syoong-s/stock/app/internal/market"
	"github.com/Syoong-s/stock/app/internal/model"
	"github.com/Syoong-s/stock/app/internal/research"
	"github.com/Syoong-s/stock/app/internal/store"
)

const MaxWatch = 50
const MaxLog = 1500

var Version = "dev"
var errPartialPurge = errors.New("已取消订阅，但部分本地文件无法删除。请检查数据目录")

type stock struct {
	Subscription
	week                    *market.Week
	initial                 *market.Quote
	history                 market.History
	fit                     *model.Fit
	fitError                string
	trainedDate             string
	report                  *research.Report
	pending                 *research.Request
	cancelResearch          context.CancelFunc
	log                     []Entry
	journal                 store.Journal
	journalProblem          bool
	busy, manual            bool
	lastAttempt, lastMinute time.Time
	failure, aiError        string
}

// Service protects its publication state with one mutex. Expensive network
// and training work takes place outside that mutex on immutable snapshots.
type Service struct {
	mu              sync.Mutex
	ctx             context.Context
	stop            context.CancelFunc
	wg              sync.WaitGroup
	files           store.Files
	vault           store.Vault
	feed            market.Source
	ai              research.Researcher
	now             func() time.Time
	prefs           preferences
	watch           map[string]*stock
	wake            chan struct{}
	problem         string
	calendarAttempt string
	closed          bool
}

// Open restores caches before any network activity. Malformed settings
// block writes, preserving the user's file for recovery.
func Open(root string, feed market.Source, ai research.Researcher, vault store.Vault, now func() time.Time) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{ctx: ctx, stop: cancel, files: store.Files{Root: root}, vault: vault, feed: feed, ai: ai, now: now,
		prefs: preferences{Version: 1, Settings: Defaults()}, watch: map[string]*stock{}, wake: make(chan struct{}, 1)}
	if root == "" || os.MkdirAll(root, 0700) != nil {
		s.problem = "无法访问数据目录，请检查当前账户的写入权限"
		return s
	}
	var p preferences
	err := s.files.Read("", store.Settings, &p)
	if err == nil {
		if !validPreferences(p) {
			s.problem = "设置内容异常。请先备份数据目录，再移走 settings.json 并重启"
			return s
		}
		s.prefs = p
	} else if !errors.Is(err, os.ErrNotExist) {
		s.problem = "无法读取 settings.json，文件已保留。请先备份，再移走此文件并重启"
		return s
	}
	var calendar market.Annual
	if s.files.Read("", store.Calendar, &calendar) == nil && calendar.Year == now().In(market.Beijing).Year() {
		market.InstallAnnual(calendar)
	}
	for _, sub := range s.prefs.Watch {
		state := s.restore(sub)
		state.manual = !sub.Paused && s.prefs.Settings.Auto
		s.watch[sub.Symbol] = state
	}
	s.wg.Add(1)
	go s.loop()
	s.notify()
	return s
}

// validPreferences checks canonical symbols before using saved subscriptions.
func validPreferences(p preferences) bool {
	if p.Version != 1 || len(p.Watch) > MaxWatch || p.Settings.Validate() != nil || len(p.Secret) > 100000 {
		return false
	}
	seen := map[string]bool{}
	for _, sub := range p.Watch {
		if !market.ValidSymbol(sub.Symbol) || seen[sub.Symbol] {
			return false
		}
		seen[sub.Symbol] = true
	}
	return true
}

// restore reads each cache independently. A single bad stock cannot prevent
// other subscriptions from opening or refreshing.
func (s *Service) restore(sub Subscription) *stock {
	st := &stock{Subscription: sub}
	var week market.Week
	if s.files.Read(sub.Symbol, store.Week, &week) == nil && market.ValidateWeek(week, sub.Symbol) == nil {
		st.week = &week
		st.Name = week.Quote.Name
	}
	var history market.History
	if s.files.Read(sub.Symbol, store.History, &history) == nil && market.ValidHistory(history, sub.Symbol) {
		st.history = history
	}
	var report research.Report
	if s.files.Read(sub.Symbol, store.Report, &report) == nil && report.Validate(sub.Symbol) {
		st.report = &report
	}
	var log []Entry
	if s.files.Read(sub.Symbol, store.Log, &log) == nil && len(log) <= MaxLog {
		st.log = slices.DeleteFunc(log, func(e Entry) bool { return !e.valid() })
	}
	return st
}

// Close cancels outstanding calls, then waits for all writers to finish.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	s.stop()
	s.mu.Unlock()
	s.wg.Wait()
}

// writable fails closed on corrupt preferences or application shutdown.
func (s *Service) writable() error {
	if s.closed {
		return errors.New("程序正在退出")
	}
	if s.problem != "" {
		return errors.New(s.problem)
	}
	return nil
}

// commit writes preferences before replacing the in-memory representation.
func (s *Service) commit(p preferences) error {
	if err := s.writable(); err != nil {
		return err
	}
	if err := s.files.Write("", store.Settings, p); err != nil {
		return errors.New("设置保存失败，请检查磁盘空间和目录权限")
	}
	s.prefs = p
	return nil
}

// Subscribe resolves the ticker before saving it. A second concurrent add is
// checked again after the network operation to avoid duplicate subscriptions.
func (s *Service) Subscribe(raw string) (string, error) {
	symbol, err := market.Symbol(raw)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	if s.watch[symbol] != nil {
		s.mu.Unlock()
		return symbol, nil
	}
	err = s.writable()
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	quotes, err := s.feed.Quotes(s.ctx, []string{symbol})
	if err != nil {
		return "", err
	}
	q, ok := quotes[symbol]
	if !ok || q.Symbol != symbol {
		return "", errors.New("没有找到对应股票，请检查代码")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.watch[symbol] != nil {
		return symbol, nil
	}
	if len(s.prefs.Watch) >= MaxWatch {
		return "", errors.New("最多同时订阅 50 只股票")
	}
	sub := Subscription{Symbol: symbol, Name: q.Name}
	p := s.prefs
	p.Watch = append(slices.Clone(p.Watch), sub)
	if err = s.commit(p); err != nil {
		return "", err
	}
	st := s.restore(sub)
	w := market.MakeWeek(s.now(), q, st.history, nil, []string{"正在补充历史行情"})
	if st.week == nil || st.week.Quote.At.Before(q.At) {
		st.week = &w
	}
	st.initial = &q
	st.manual = true
	s.watch[symbol] = st
	s.notify()
	return symbol, nil
}

// Pause invalidates in-flight work by replacing the state pointer. Neither a
// stale refresh nor a late paid response can write to a resumed subscription.
func (s *Service) Pause(symbol string, paused bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.watch[symbol]
	if st == nil {
		return errors.New("订阅不存在")
	}
	if st.Paused == paused {
		return nil
	}
	p := s.prefs
	p.Watch = slices.Clone(p.Watch)
	for i := range p.Watch {
		if p.Watch[i].Symbol == symbol {
			p.Watch[i].Paused = paused
		}
	}
	if err := s.commit(p); err != nil {
		return err
	}
	if st.cancelResearch != nil {
		st.cancelResearch()
	}
	next := *st
	next.Paused = paused
	next.manual = !paused
	next.busy = false
	next.initial = nil
	next.pending = nil
	next.cancelResearch = nil
	s.watch[symbol] = &next
	s.notify()
	return nil
}

// SetFusion lets each stock opt out of the news correction independently.
// The last report stays available for reading and no new API call is made.
func (s *Service) SetFusion(symbol string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.watch[symbol]
	if st == nil {
		return errors.New("订阅不存在")
	}
	if st.LocalOnly == !enabled {
		return nil
	}
	p := s.prefs
	p.Watch = slices.Clone(p.Watch)
	for i := range p.Watch {
		if p.Watch[i].Symbol == symbol {
			p.Watch[i].LocalOnly = !enabled
		}
	}
	if err := s.commit(p); err != nil {
		return err
	}
	st.LocalOnly = !enabled
	s.record(st, s.now().In(market.Beijing))
	return nil
}

// Remove optionally erases only this symbol's owned files after unsubscribing.
func (s *Service) Remove(symbol string, purge bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.watch[symbol]
	if st == nil {
		return errors.New("订阅不存在")
	}
	p := s.prefs
	p.Watch = slices.DeleteFunc(slices.Clone(p.Watch), func(item Subscription) bool { return item.Symbol == symbol })
	if err := s.commit(p); err != nil {
		return err
	}
	if st.cancelResearch != nil {
		st.cancelResearch()
	}
	delete(s.watch, symbol)
	if purge && s.files.Purge(symbol) != nil {
		return errPartialPurge
	}
	return nil
}

// Save leaves a blank key untouched only for the same recipient. When the
// endpoint changes, an old credential cannot be silently reused.
func (s *Service) Save(settings Settings, key string, clearKey bool) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	if len(key) > 4096 || strings.IndexFunc(key, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return errors.New("密钥格式异常")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prefs
	old := p.Settings
	p.Settings = settings
	if clearKey || old.AI.Endpoint() != settings.AI.Endpoint() || old.AI.Provider != settings.AI.Provider {
		p.Secret = ""
	}
	if key != "" && !clearKey {
		var err error
		p.Secret, err = s.vault.Seal(key, settings.AI.Endpoint())
		if err != nil {
			return err
		}
	}
	secretChanged := p.Secret != s.prefs.Secret
	if err := s.commit(p); err != nil {
		return err
	}
	for _, st := range s.watch {
		if old.AI != settings.AI || secretChanged || old.Hours != settings.Hours {
			st.pending = nil
			st.aiError = ""
			if st.cancelResearch != nil {
				st.cancelResearch()
			}
		}
		if old.Band != settings.Band {
			st.fit = nil
			st.trainedDate = ""
		}
		if !old.Auto && settings.Auto && !st.Paused {
			st.manual = true
		}
	}
	s.notify()
	return nil
}

// Refresh queues a single manual operation, coalescing repeated clicks.
func (s *Service) Refresh(symbol string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writable(); err != nil {
		return err
	}
	if symbol != "" && s.watch[symbol] == nil {
		return errors.New("订阅不存在")
	}
	for code, st := range s.watch {
		if (symbol == "" || code == symbol) && !st.Paused && !st.busy {
			st.manual = true
		}
	}
	s.notify()
	return nil
}

// notify coalesces wake-ups while the worker is busy.
func (s *Service) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
