package market

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// TestSymbol exercises both exchange conventions and unsafe file names.
func TestSymbol(t *testing.T) {
	for given, want := range map[string]string{"600519": "sh600519", " SH.688981 ": "sh688981", "000001.SZ": "sz000001", "sz300750": "sz300750", "920001": "bj920001", "BJ920001": "bj920001"} {
		s, err := Symbol(given)
		if err != nil || s != want || !ValidSymbol(s) {
			t.Errorf("%q = %q %v", given, s, err)
		}
	}
	for _, bad := range []string{"", "123", "000000", "000001.sh", "sh600519.sz", "sz600519", "../600519", "sh600519/", "sh000001", "510300", "430090", "999999", "600519\x00"} {
		if _, err := Symbol(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// at interprets test timestamps explicitly in Beijing.
func at(t *testing.T, stamp string) time.Time {
	t.Helper()
	v, err := time.ParseInLocation("2006-01-02 15:04", stamp, Beijing)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestClock covers lunch, auctions, public holidays, weekends and timezones.
func TestClock(t *testing.T) {
	for _, tc := range []struct {
		stamp, phase, expected string
		poll                   bool
	}{
		{"2026-12-21 09:10", "盘前", "2026-12-18", false},
		{"2026-12-21 09:15", "开盘竞价", "2026-12-18", true},
		{"2026-12-21 10:21", "交易中", "2026-12-21", true},
		{"2026-12-21 12:30", "午间休市", "2026-12-21", false},
		{"2026-12-21 14:58", "收盘竞价", "2026-12-21", true},
		{"2026-12-21 15:25", "盘后", "2026-12-21", true},
		{"2026-12-21 17:00", "已收盘", "2026-12-21", false},
		{"2026-02-23 14:15", "休市", "2026-02-13", false},
		{"2026-10-05 14:00", "休市", "2026-09-30", false},
		{"2026-12-20 01:00", "休市", "2026-12-18", false},
	} {
		now := at(t, tc.stamp).UTC()
		if Phase(now) != tc.phase || Polling(now) != tc.poll || ExpectedSession(now) != tc.expected {
			t.Errorf("%s: got %s %v %s", tc.stamp, Phase(now), Polling(now), ExpectedSession(now))
		}
	}
	if CalendarKnown(at(t, "2031-06-01 12:00")) {
		t.Fatal("false calendar coverage")
	}
}

// TestTargetDate checks weekends, official closures, year changes and the
// deliberate absence of a displayed target when the calendar is unavailable.
func TestTargetDate(t *testing.T) {
	for date, want := range map[string]string{
		"2025-12-31": "2026-01-05", "2026-09-30": "2026-10-08", "2026-12-18": "2026-12-21",
		"2026-12-21": "2026-12-22", "2031-03-03": "", "2026-02-30": "",
	} {
		if next := NextSession(date); next != want {
			t.Errorf("%s: got %q, want %q", date, next, want)
		}
	}
}

// sampleQuote supplies a valid daily print with no data-source dependency.
func sampleQuote(t *testing.T, stamp string) Quote {
	when := at(t, stamp)
	return Quote{Symbol: "sz000001", Name: "虚拟标的", At: when, Previous: 10, Bar: Bar{Date: when.Format(time.DateOnly), Open: 10, High: 11, Low: 9, Close: 10.25, Volume: 1234, Amount: 12500}}
}

// TestFreshness requires a completed close after the exchange day ends.
func TestFreshness(t *testing.T) {
	for _, tc := range []struct {
		now, quote string
		valid      bool
	}{
		{"2026-12-18 10:01", "2026-12-18 10:00", true},
		{"2026-12-18 10:07", "2026-12-18 10:00", false},
		{"2026-12-18 10:07", "2026-12-18 10:20", false},
		{"2026-12-18 12:55", "2026-12-18 11:30", true},
		{"2026-12-18 13:13", "2026-12-18 11:30", false},
		{"2026-12-20 06:10", "2026-12-18 14:59", false},
		{"2026-12-20 06:10", "2026-12-18 15:00", true},
		{"2026-12-21 10:10", "2026-12-18 15:00", false},
	} {
		if reason := Freshness(at(t, tc.now), sampleQuote(t, tc.quote)); (reason == "") != tc.valid {
			t.Errorf("%+v %s", tc, reason)
		}
	}
	q := sampleQuote(t, "2026-12-18 15:00")
	q.Volume = 0
	if Freshness(q.At, q) == "" {
		t.Fatal("suspension not detected")
	}
}

// TestWeek checks calendar truncation and exclusion of later minute points.
func TestWeek(t *testing.T) {
	q := sampleQuote(t, "2026-12-18 10:00")
	h := History{Symbol: q.Symbol}
	var sessions []Session
	for _, date := range []string{"2026-12-11", "2026-12-14", "2026-12-15", "2026-12-16", "2026-12-17", "2026-12-18", "2026-12-21"} {
		b := q.Bar
		b.Date = date
		h.Raw = append(h.Raw, b)
		sessions = append(sessions, Session{Date: date, Points: [][]float64{{930, 10, 100}, {1001, 11, 101}}})
	}
	w := MakeWeek(q.At.UTC(), q, h, sessions, nil)
	if len(w.Daily) != 5 || w.From != "2026-12-12" || len(w.Minutes) != 5 || len(w.Minutes[4].Points) != 1 || len(sessions[5].Points) != 2 {
		t.Fatalf("invalid weekly bounds %+v", w)
	}
	if !slices.Equal(w.Warnings, []string{"分时较当前报价滞后，图表可能未更新", "部分交易日的分钟序列可能不完整"}) || ValidateWeek(w, q.Symbol) != nil {
		t.Fatal(w.Warnings)
	}
	w.Minutes[0].Points[0] = nil
	if ValidateWeek(w, q.Symbol) == nil {
		t.Fatal("accepted malformed cached session")
	}
}

// TestVolumeUnits covers the STAR-board share convention and GB18030 names.
func TestVolumeUnits(t *testing.T) {
	fields := make([]string, 49)
	for i, x := range map[int]string{1: "虚构科技", 2: "600001", 3: "10", 4: "10", 5: "10", 6: "1000", 9: "9.9", 10: "2", 19: "10.1", 20: "3", 30: "20261218150000", 33: "10.5", 34: "9.5", 35: "10/1000/1000000", 38: "2.35"} {
		fields[i] = x
	}
	line := "v_sh600001=\"" + strings.Join(fields, "~") + "\";"
	raw, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	q := decodeQuotes(raw, []string{"sh600001"})["sh600001"]
	if q.Name != "虚构科技" || q.Volume != 100000 || q.Amount != 1000000 || q.Asks[0].Lots != 3 || q.Bids[0].Price != 9.9 || q.Turnover != 2.35 {
		t.Fatal(q)
	}
	if _, ok := parseQuote("sh688001", fields); ok {
		t.Fatal("inner ticker mismatch")
	}
	fields[2] = "688001"
	fields[35] = "10/1000/10000"
	q, ok := parseQuote("sh688001", fields)
	if !ok || q.Volume != 1000 {
		t.Fatal(q)
	}
	fields[3] = "NaN"
	if _, ok := parseQuote("sh688001", fields); ok {
		t.Fatal("accepted NaN")
	}
}

// TestMinuteProtocol checks absent BSE amounts and invalid clock fields.
func TestMinuteProtocol(t *testing.T) {
	s, ok := parseSession(seriesDay{Date: "20261218", Previous: "12", Data: []string{"0930 10.5 23", "0931 10.6 30", "0931 10.7 33", "0960 10.9 40", "1500 11 100"}}, "bj920001")
	if !ok || len(s.Points) != 3 || len(s.Points[0]) != 3 || s.Points[0][2] != 2300 {
		t.Fatal(s)
	}
	if _, ok := parseSession(seriesDay{Date: "bad"}, "sz000001"); ok {
		t.Fatal("accepted invalid date")
	}
}

// roundTrip lets tests supply deterministic HTTP responses.
type roundTrip func(*http.Request) (*http.Response, error)

// RoundTrip implements http.RoundTripper without external traffic.
func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestRawFallback verifies the extra corporate-action object and raw fallback.
func TestRawFallback(t *testing.T) {
	f := NewFeed()
	f.Client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		body := "null"
		if r.URL.Host == "web.ifzq.gtimg.cn" {
			body = `{"code":0,"data":{"sz000001":{"day":[["2026-12-18","10","11","11","10","600",{}],["2026-12-17","10","10","11","10","400"]]}}}`
			if strings.HasSuffix(r.URL.RawQuery, "qfq") {
				body = "invalid"
			}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	h, err := f.History(t.Context(), "sz000001")
	if err != nil || h.Adjusted || len(h.Bars) != 2 || h.Bars[0].Volume != 40000 || h.RawSource != "腾讯财经" {
		t.Fatalf("%+v %v", h, err)
	}
	b, err := json.Marshal(h)
	if err != nil || len(b) == 0 {
		t.Fatal(err)
	}
}

// TestAlternateQuote checks the secondary snapshot on connection failure
// and verifies that explicit server denials stop further requests.
func TestAlternateQuote(t *testing.T) {
	for _, status := range []int{0, 403, 429} {
		f := NewFeed()
		calls := 0
		f.Client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.Host == "qt.gtimg.cn" {
				if status == 0 {
					return nil, io.ErrUnexpectedEOF
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
			fields := make([]string, 49)
			for i, x := range map[int]string{1: "测试证券", 2: "000001", 3: "10", 4: "9", 5: "10", 6: "1000", 30: "20261218150000", 33: "10.50", 34: "9.50"} {
				fields[i] = x
			}
			body, _ := json.Marshal(map[string]any{"code": 0, "data": map[string]any{"sz000001": map[string]any{"qt": map[string]any{"sz000001": fields}}}})
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
		})
		prices, err := f.Quotes(t.Context(), []string{"sz000001"})
		if status == 0 {
			if err != nil || calls != 2 || prices["sz000001"].Close != 10 {
				t.Fatal(calls, prices, err)
			}
		} else if err == nil || calls != 1 {
			t.Fatal("retried denied request", calls)
		}
	}
}

// TestHalfHours confirms that an incomplete interval cannot enter the
// checkpoint fit and that volume is expressed in individual shares.
func TestHalfHours(t *testing.T) {
	f := NewFeed()
	f.Client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		body := `[{"day":"2026-12-18 10:00:00","open":"10","close":"11","low":"9","high":"12","volume":"1200"},{"day":"2026-12-18 10:02:00","open":"10","close":"11","low":"9","high":"12","volume":"90"}]`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	p := f.halfHours(t.Context(), "sz000001")
	if len(p) != 1 || p[0].Date != "2026-12-18" || p[0].Volume != 1200 || p[0].End != 1000 {
		t.Fatal(p)
	}
}
