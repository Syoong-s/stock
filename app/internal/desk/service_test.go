package desk

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Syoong-s/stock/app/internal/example"
	"github.com/Syoong-s/stock/app/internal/market"
	"github.com/Syoong-s/stock/app/internal/model"
	"github.com/Syoong-s/stock/app/internal/research"
	"github.com/Syoong-s/stock/app/internal/store"
)

type testClock struct{ offset atomic.Int64 }

// Now advances the simulated exchange clock without sleeping.
func (c *testClock) Now() time.Time { return example.Clock().Add(time.Duration(c.offset.Load())) }

type testVault struct{}

// Seal rejects test-suite mistakes and never writes plaintext credentials.
func (testVault) Seal(s, endpoint string) (string, error) {
	if s != "fake-secret" {
		return "", errors.New("test secret expected")
	}
	return "protected:" + endpoint, nil
}

// Open checks recipient binding in the fake vault.
func (testVault) Open(v, endpoint string) (string, error) {
	if v != "protected:"+endpoint {
		return "", errors.New("recipient mismatch")
	}
	return "fake-secret", nil
}

type testFeed struct {
	example.Feed
	calls   atomic.Int32
	stale   atomic.Bool
	fail    atomic.Bool
	advance atomic.Int64
	block   chan struct{}
	start   chan struct{}
	once    sync.Once
}

// Quotes instruments batches and simulates time drift or an unavailable host.
func (f *testFeed) Quotes(ctx context.Context, ss []string) (map[string]market.Quote, error) {
	f.calls.Add(1)
	if f.fail.Load() {
		return nil, errors.New("连接失败")
	}
	quotes, err := f.Feed.Quotes(ctx, ss)
	for code, q := range quotes {
		if f.stale.Load() {
			q.At = q.At.Add(-3 * time.Second)
		}
		offset := time.Duration(f.advance.Load())
		q.At = q.At.Add(offset)
		if offset > 0 {
			q.Close += .04
			q.High = max(q.High, q.Close)
		}
		quotes[code] = q
	}
	return quotes, err
}

// History can be held until after an unsubscribe to exercise publication races.
func (f *testFeed) History(ctx context.Context, symbol string) (market.History, error) {
	if f.block != nil {
		f.once.Do(func() { close(f.start) })
		select {
		case <-ctx.Done():
			return market.History{}, ctx.Err()
		case <-f.block:
		}
	}
	return f.Feed.History(ctx, symbol)
}

type analyst struct {
	calls atomic.Int32
	hold  chan struct{}
	last  chan research.Request
}

// Run returns an auditable structured fixture and no actual outbound traffic.
func (a *analyst) Run(ctx context.Context, r research.Request, key string) (research.Findings, []research.Source, error) {
	a.calls.Add(1)
	if key != "fake-secret" {
		return research.Findings{}, nil, errors.New("test key mismatch")
	}
	if a.last != nil {
		a.last <- r
	}
	if a.hold != nil {
		select {
		case <-ctx.Done():
			return research.Findings{}, nil, ctx.Err()
		case <-a.hold:
		}
	}
	report := example.Report(r.Symbol, r.Config, r.Reference)
	return report.Findings, report.Sources, nil
}

// until waits on a test condition with a diagnostic bound, never an assumption
// about how quickly a race-instrumented CPU can fit a model.
func until(t *testing.T, test func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !test() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for background state")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// ready selects a subscription only once its immutable state is published.
func ready(t *testing.T, s *Service, symbol string) *Detail {
	t.Helper()
	var d *Detail
	until(t, func() bool {
		d = s.Snapshot(symbol).Detail
		return d != nil && d.Symbol == symbol && !d.Busy && !d.Researching
	})
	return d
}

// TestEndToEnd exercises persistence, single-use consent, digest stability,
// retained research, scheduled updates and expiry. Real API usage must be zero.
func TestEndToEnd(t *testing.T) {
	root := t.TempDir()
	f := &testFeed{}
	a := &analyst{last: make(chan research.Request, 1)}
	clock := &testClock{}
	s := Open(root, f, a, testVault{}, clock.Now)
	defer s.Close()
	if _, err := s.Subscribe("bad"); err == nil || f.calls.Load() != 0 {
		t.Fatal("queried invalid code")
	}
	code, err := s.Subscribe("000001")
	if err != nil {
		t.Fatal(err)
	}
	d := ready(t, s, code)
	if f.calls.Load() != 1 || !d.Forecast.Ready || len(d.Log) != 1 || len(d.Week.Minutes) != 5 {
		t.Fatalf("initial load %s %d", d.Forecast.Reason, f.calls.Load())
	}
	if _, err = s.Subscribe("000001.SZ"); err != nil || f.calls.Load() != 1 || len(s.Snapshot("").Watch) != 1 {
		t.Fatal("duplicate subscription")
	}
	if _, err = s.Subscribe("920001"); err != nil {
		t.Fatal(err)
	}
	ready(t, s, "bj920001")
	p := Defaults()
	if err = s.Save(p, "fake-secret", false); err != nil {
		t.Fatal(err)
	}
	preview, err := s.Preview(code)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(preview.Data, "bj920001") || strings.Contains(preview.Data, "fake-secret") || strings.Contains(preview.Data, "research") {
		t.Fatal("attachment includes unrelated data")
	}
	before, err := s.files.Bytes(code, store.Week)
	if err != nil || string(before) != preview.Data {
		t.Fatal("preview mismatch")
	}
	f.advance.Store(int64(time.Minute))
	clock.offset.Store(int64(time.Minute))
	s.notify()
	until(t, func() bool {
		snap := s.Snapshot(code)
		return !snap.Detail.Busy && snap.Detail.Week.Quote.At.Equal(clock.Now())
	})
	if a.calls.Load() != 0 {
		t.Fatal("automatic research request")
	}
	if err = s.Analyze(code, preview.Digest); err != nil {
		t.Fatal(err)
	}
	if err = s.Analyze(code, preview.Digest); err == nil {
		t.Fatal("confirmation reused")
	}
	d = ready(t, s, code)
	sent := <-a.last
	if sent.Data != string(before) || d.Report == nil || d.Report.Reference != preview.Reference || !d.Forecast.AI || d.Forecast.Shift == 0 {
		t.Fatalf("bad fusion %+v", d.Forecast)
	}
	if _, err = s.SourceURL(code, -1); err == nil {
		t.Fatal("opened unsafe link")
	}
	if err = s.SetFusion(code, false); err != nil {
		t.Fatal(err)
	}
	beforeToggle := s.Snapshot(code).Detail
	if beforeToggle.Forecast.Prob != beforeToggle.Forecast.Local || beforeToggle.Forecast.AI || !beforeToggle.LocalOnly || beforeToggle.Report == nil || s.Snapshot("bj920001").Detail.LocalOnly {
		t.Fatal("per-stock opt-out failed")
	}
	if err = s.SetFusion(code, true); err != nil || !s.Snapshot(code).Detail.Forecast.AI {
		t.Fatal("could not reuse report")
	}
	if err = s.Refresh(code); err != nil {
		t.Fatal(err)
	}
	ready(t, s, code)
	if a.calls.Load() != 1 {
		t.Fatal("paid operation repeated")
	}
	for _, v := range []string{store.Settings, store.Week, store.History, store.Log, store.Report} {
		sym := code
		if v == store.Settings {
			sym = ""
		}
		data, err := s.files.Bytes(sym, v)
		if err != nil || !json.Valid(data) || strings.Contains(string(data), "fake-secret") {
			t.Fatalf("unsafe file %s %v", v, err)
		}
	}
	serialized, _ := json.Marshal(s.Snapshot(code))
	if strings.Contains(string(serialized), "protected:") || strings.Contains(string(serialized), "fake-secret") {
		t.Fatal("secret exposed in IPC")
	}
	if err = s.Pause("bj920001", true); err != nil {
		t.Fatal(err)
	}
	p.Auto = false
	if err = s.Save(p, "", false); err != nil {
		t.Fatal(err)
	}
	s.Close()
	count := f.calls.Load()
	restored := Open(root, f, a, testVault{}, clock.Now)
	defer restored.Close()
	until(t, func() bool { return restored.Snapshot(code).Detail.Forecast.Ready })
	if f.calls.Load() != count || !restored.Snapshot(code).Detail.Forecast.AI || !restored.Snapshot("bj920001").Detail.Paused {
		t.Fatal("restore lost state or made a network call")
	}
	clock.offset.Store(int64(7 * time.Hour))
	if restored.Snapshot(code).Detail.Remaining != 0 || restored.Snapshot(code).Detail.Forecast.AI {
		t.Fatal("expired report reused")
	}
	p.AI = research.Config{Provider: "openai", Model: "gpt-5.4-mini", BaseURL: research.OpenAIBase}
	if err = restored.Save(p, "", false); err != nil || restored.Snapshot(code).KeySet {
		t.Fatal("secret followed a different recipient")
	}
}

// TestReplicasAndOutage preserves the newest quote if replicas differ by
// seconds, while a genuine network failure visibly suspends the forecast.
func TestReplicasAndOutage(t *testing.T) {
	f := &testFeed{}
	s := Open(t.TempDir(), f, &analyst{}, testVault{}, example.Clock)
	defer s.Close()
	code, err := s.Subscribe("920001")
	if err != nil {
		t.Fatal(err)
	}
	first := ready(t, s, code)
	f.stale.Store(true)
	if err = s.Refresh(code); err != nil {
		t.Fatal(err)
	}
	second := ready(t, s, code)
	if second.Error != "" || !second.Forecast.Ready || !second.Week.Quote.At.Equal(first.Week.Quote.At) {
		t.Fatal(second.Error)
	}
	f.fail.Store(true)
	if err = s.Refresh(code); err != nil {
		t.Fatal(err)
	}
	offline := ready(t, s, code)
	if offline.Forecast.Ready || offline.Error == "" || offline.Week == nil {
		t.Fatal("failed refresh showed a signal")
	}
}

// TestUnsubscribeDuringWrite guarantees cancellation by identity, even for
// a source that finishes after files have been explicitly removed.
func TestUnsubscribeDuringWrite(t *testing.T) {
	root := t.TempDir()
	f := &testFeed{start: make(chan struct{}), block: make(chan struct{})}
	s := Open(root, f, &analyst{}, testVault{}, example.Clock)
	defer s.Close()
	code, err := s.Subscribe("600519")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.start:
	case <-time.After(4 * time.Second):
		t.Fatal("worker did not start")
	}
	if err = s.Remove(code, true); err != nil {
		t.Fatal(err)
	}
	close(f.block)
	s.Close()
	if _, err = s.files.Bytes(code, store.Week); !errors.Is(err, os.ErrNotExist) || len(s.Snapshot("").Watch) != 0 {
		t.Fatal("deleted state returned")
	}
}

// TestPauseCancelsResearch covers a paid response that loses its owner.
func TestPauseCancelsResearch(t *testing.T) {
	a := &analyst{hold: make(chan struct{}), last: make(chan research.Request, 1)}
	s := Open(t.TempDir(), &testFeed{}, a, testVault{}, example.Clock)
	defer s.Close()
	code, err := s.Subscribe("000001")
	if err != nil {
		t.Fatal(err)
	}
	ready(t, s, code)
	if err = s.Save(Defaults(), "fake-secret", false); err != nil {
		t.Fatal(err)
	}
	r, err := s.Preview(code)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Analyze(code, r.Digest); err != nil {
		t.Fatal(err)
	}
	select {
	case <-a.last:
	case <-time.After(4 * time.Second):
		t.Fatal("no call")
	}
	if err = s.Pause(code, true); err != nil {
		t.Fatal(err)
	}
	close(a.hold)
	s.Close()
	d := s.Snapshot(code).Detail
	if !d.Paused || d.Researching || d.Forecast.Ready || d.Report != nil {
		t.Fatal("paused signal published")
	}
}

// TestCorruptPreferences preserves the original file and performs no calls.
func TestCorruptPreferences(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, store.Settings)
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	f := &testFeed{}
	s := Open(root, f, &analyst{}, testVault{}, example.Clock)
	defer s.Close()
	if s.Snapshot("").Problem == "" || s.Save(Defaults(), "", false) == nil || f.calls.Load() != 0 {
		t.Fatal("damaged file silently replaced")
	}
}

// TestIndependentAudit uses at most one resolved forecast per trading date.
func TestIndependentAudit(t *testing.T) {
	now := example.Clock()
	p := Defaults()
	entry := Entry{QuoteAt: now, Band: p.Band, ResearchModel: "dashscope/qwen-plus", Price: 10, AI: true, Local: model.Prob{.6, .2, .2}, Prob: model.Prob{.55, .2, .25}, Outcome: &Outcome{Change: 2}}
	log := []Entry{entry, entry, entry}
	log[2].QuoteAt = now.AddDate(0, 0, -1)
	a := audit(log, p)
	if a.Days != 2 || a.Combined <= a.Local {
		t.Fatal(a)
	}
}

// TestValidationAndBridge rejects unexpected IPC and unsupported settings.
func TestValidationAndBridge(t *testing.T) {
	s := Open(t.TempDir(), &testFeed{}, &analyst{}, testVault{}, example.Clock)
	defer s.Close()
	b := NewBridge(s, func(string) error { t.Fatal("unexpected shell invocation"); return nil })
	p := Defaults()
	p.Interval = 0
	if p.Validate() == nil {
		t.Fatal("invalid interval")
	}
	for _, cmd := range []string{"other", "source", "folder", "remove", "pause", "preview", "analyze", "save"} {
		if _, err := b.Call(cmd, Input{Symbol: "../"}); err == nil {
			t.Error(cmd)
		}
	}
}

// TestClosingAuction exercises a weekend, missing sessions and a daily
// cache from the morning. Neither an unfinished price nor a later day wins.
func TestClosingAuction(t *testing.T) {
	q := example.Generate("sz000001").Quote
	q.Date = "2026-12-21"
	q.At = time.Date(2026, 12, 21, 14, 59, 59, 0, market.Beijing)
	raw := []market.Bar{q.Bar}
	raw[0].Close = q.Low
	if _, ok := nextClose("2026-12-18", q, raw); ok {
		t.Fatal("early outcome")
	}
	q.At = q.At.Add(time.Second).UTC()
	for _, cache := range [][]market.Bar{nil, raw} {
		price, ok := nextClose("2026-12-18", q, cache)
		if !ok || price.Close != q.Close {
			t.Fatal("incorrect final price", price)
		}
	}
	if _, ok := nextClose("2026-12-17", q, raw); ok {
		t.Fatal("skipped missing Friday")
	}
}

// TestHorizonChange covers research issued before Monday's first transaction.
// A multi-hour TTL must not let that report influence Tuesday's target.
func TestHorizonChange(t *testing.T) {
	p := Defaults()
	q := example.Generate("sz000001").Quote
	st := &stock{week: &market.Week{Quote: q}}
	created := time.Date(2026, 12, 21, 9, 0, 0, 0, market.Beijing)
	r := &research.Report{Config: p.AI, QuoteAt: q.At.UTC(), Created: created, Expires: created.Add(8 * time.Hour)}
	st.report = r
	if st.researchLife(created, p) != 1 {
		t.Fatal("pre-open forecast was blocked")
	}
	st.week.Quote.Date = "2026-12-21"
	st.week.Quote.At = created.Add(30 * time.Minute)
	if r.Remaining(st.week.Quote.At, p.AI, p.Hours) == 0 || st.researchLife(st.week.Quote.At, p) != 0 {
		t.Fatal("pre-open report crossed a horizon boundary")
	}
}

// TestOfflineAttachment preserves the inspected raw prices separately from
// a damaged model history. No market request is made on offline startup.
func TestOfflineAttachment(t *testing.T) {
	root := t.TempDir()
	feed := &testFeed{}
	s := Open(root, feed, &analyst{}, testVault{}, example.Clock)
	defer s.Close()
	code, err := s.Subscribe("000001")
	if err != nil {
		t.Fatal(err)
	}
	ready(t, s, code)
	p := Defaults()
	p.Auto = false
	if err = s.Save(p, "", false); err != nil {
		t.Fatal(err)
	}
	before, err := s.Preview(code)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if err = s.files.Write(code, store.History, market.History{}); err != nil {
		t.Fatal(err)
	}
	count := feed.calls.Load()
	next := Open(root, feed, &analyst{}, testVault{}, example.Clock)
	defer next.Close()
	until(t, func() bool { return strings.Contains(next.Snapshot(code).Detail.Forecast.Reason, "221") })
	after, err := next.Preview(code)
	if err != nil || after.Data != before.Data || feed.calls.Load() != count {
		t.Fatal("altered intact week on offline restart", err)
	}
}

// TestPreviewIntegrity blocks extra private data added outside this process.
func TestPreviewIntegrity(t *testing.T) {
	s := Open(t.TempDir(), &testFeed{}, &analyst{}, testVault{}, example.Clock)
	defer s.Close()
	code, err := s.Subscribe("000001")
	if err != nil {
		t.Fatal(err)
	}
	ready(t, s, code)
	var changed map[string]any
	if err = s.files.Read(code, store.Week, &changed); err != nil {
		t.Fatal(err)
	}
	changed["unrelated"] = "private"
	if err = s.files.Write(code, store.Week, changed); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Preview(code); err == nil {
		t.Fatal("accepted edited attachment")
	}
}

// TestSessionRecovery preserves distinct early and late observations, uses
// newer revisions for duplicate minutes and leaves old UI snapshots intact.
func TestSessionRecovery(t *testing.T) {
	a := []market.Session{{Date: "2026-12-18", Previous: 10, Points: [][]float64{{930, 10, 20}, {931, 11, 25}, {934, 10, 60}}}}
	b := []market.Session{{Date: "2026-12-18", Points: [][]float64{{931, 11, 27}, {932, 10, 45}, {935, 9, 80}}}}
	out := mergeSessions(a, b)
	if len(out) != 1 || out[0].Previous != 10 || len(out[0].Points) != 5 || out[0].Points[1][2] != 27 || len(a[0].Points) != 3 || a[0].Points[1][2] != 25 {
		t.Fatal(out)
	}
}

// TestPartialPurgeWarning uses a non-empty directory in place of a managed
// file. Unsubscribing must finish without retrying against another symbol.
func TestPartialPurgeWarning(t *testing.T) {
	s := Open(t.TempDir(), &testFeed{}, &analyst{}, testVault{}, example.Clock)
	defer s.Close()
	for _, sym := range []string{"sz000001", "bj920001"} {
		if _, err := s.Subscribe(sym); err != nil {
			t.Fatal(err)
		}
		ready(t, s, sym)
	}
	path, err := s.files.Path("sz000001", store.Report)
	if err != nil || os.Mkdir(path, 0700) != nil {
		t.Fatal("could not create obstruction")
	}
	private := filepath.Join(path, "keep.txt")
	if err = os.WriteFile(private, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	warning, err := NewBridge(s, nil).Call("remove", Input{Symbol: "sz000001", Flag: true})
	if err != nil || warning != errPartialPurge.Error() {
		t.Fatal(warning, err)
	}
	if b := s.Snapshot(""); len(b.Watch) != 1 || b.Detail.Symbol != "bj920001" {
		t.Fatal("removed wrong stock")
	}
	if _, err = os.Stat(private); err != nil {
		t.Fatal("deleted unrelated file")
	}
}

// TestCacheFiltering rejects inconsistent probabilities and invalid outcomes
// without discarding a valid record from the same restored file.
func TestCacheFiltering(t *testing.T) {
	now := example.Clock()
	good := Entry{Local: model.Prob{.4, .3, .3}, Prob: model.Prob{.41, .3, .29}, AI: true, Shift: .01, QuoteAt: now, At: now, Price: 10, Band: .5}
	bad := good
	bad.Prob[0] = .99
	future := good
	future.Outcome = &Outcome{Date: now.Format(time.DateOnly), Change: 2}
	wrong := good
	wrong.Shift = -.01
	s := Service{files: store.Files{Root: t.TempDir()}}
	if err := s.files.Write("sz000001", store.Log, []Entry{good, bad, future, wrong}); err != nil {
		t.Fatal(err)
	}
	got := s.restore(Subscription{Symbol: "sz000001"}).log
	if len(got) != 1 || got[0].Prob != good.Prob {
		t.Fatal(got)
	}
}

// TestWatchBatch exercises the multi-stock path on a simulated clock. A
// single batch must refresh every active subscription and leave pauses alone.
func TestWatchBatch(t *testing.T) {
	clock := &testClock{}
	feed := &testFeed{}
	s := Open(t.TempDir(), feed, &analyst{}, testVault{}, clock.Now)
	defer s.Close()
	codes := []string{"sz000001", "bj920001", "sh600519", "sh688981"}
	for _, code := range codes {
		if _, err := s.Subscribe(code); err != nil {
			t.Fatal(err)
		}
	}
	for _, code := range codes {
		ready(t, s, code)
	}
	if err := s.Pause(codes[0], true); err != nil {
		t.Fatal(err)
	}
	previous := feed.calls.Load()
	feed.advance.Store(int64(time.Minute))
	clock.offset.Store(int64(time.Minute))
	s.notify()
	until(t, func() bool {
		for _, code := range codes[1:] {
			d := s.Snapshot(code).Detail
			if d.Busy || !d.Forecast.Ready || !d.Week.Quote.At.Equal(clock.Now()) {
				return false
			}
		}
		return true
	})
	if feed.calls.Load() != previous+1 {
		t.Fatal("did not batch watchlist")
	}
	paused := s.Snapshot(codes[0]).Detail
	if paused.Forecast.Ready || !paused.Week.Quote.At.Equal(example.Clock()) {
		t.Fatal("polled while paused")
	}
}

// TestJournalIsolation verifies that a blocked supplemental file is visible
// without suppressing the primary export and model. No journal is sent.
func TestJournalIsolation(t *testing.T) {
	root := t.TempDir()
	feed := &testFeed{}
	s := Open(root, feed, &analyst{}, testVault{}, example.Clock)
	defer s.Close()
	path, _ := s.files.Path("sz000001", store.Quotes)
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	code, err := s.Subscribe("000001")
	if err != nil {
		t.Fatal(err)
	}
	d := ready(t, s, code)
	if !d.JournalProblem || !d.Forecast.Ready || d.Observed != 0 {
		t.Fatal("primary snapshot unavailable", d.Error, d.Forecast.Reason)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err = s.Refresh(code); err != nil {
		t.Fatal(err)
	}
	d = ready(t, s, code)
	if d.JournalProblem || d.Observed != 1 || !d.Forecast.Ready {
		t.Fatal("journal did not recover")
	}
	req, err := s.Preview(code)
	if err != nil || strings.Contains(req.Data, "quotes.jsonl") || strings.Contains(req.Data, "observed") {
		t.Fatal("invalid research attachment", err)
	}
}
