// Package market normalizes mainland equity quotes. All dates and exchange
// timestamps use Beijing time, even on machines with a different local zone.
package market

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

var Beijing = time.FixedZone("Asia/Shanghai", 8*60*60)
var symbolPattern = regexp.MustCompile(`^(?:(sh|sz|bj)[.]?)?([0-9]{6})(?:[.](sh|sz|bj))?$`)

// Symbol maps only A-share prefixes. In particular, bare 000001 is a Shenzhen
// stock, while the Shanghai index sh000001 must not become that stock.
func Symbol(raw string) (string, error) {
	match := symbolPattern.FindStringSubmatch(strings.ToLower(strings.TrimSpace(raw)))
	if match == nil || (match[1] != "" && match[3] != "") {
		return "", errors.New("请输入 6 位股票代码，例如 600519 或 000001.SZ")
	}
	digits := match[2]
	var exchange string
	switch digits[:3] {
	case "600", "601", "603", "605", "688", "689":
		exchange = "sh"
	case "000", "001", "002", "003", "300", "301", "302":
		exchange = "sz"
	default:
		if strings.HasPrefix(digits, "92") {
			exchange = "bj"
		}
	}
	if exchange == "" || digits == "000000" {
		return "", errors.New("仅支持沪深 A 股和北交所 92 开头的新代码")
	}
	if supplied := match[1] + match[3]; supplied != "" && supplied != exchange {
		return "", errors.New("交易所与代码不匹配，请直接输入 6 位数字")
	}
	return exchange + digits, nil
}

// ValidSymbol prevents noncanonical symbols from reaching a filesystem path.
func ValidSymbol(symbol string) bool {
	canonical, err := Symbol(symbol)
	return err == nil && symbol == canonical
}

// Bar holds a single session. Volume is always expressed in shares.
type Bar struct {
	Date   string  `json:"date"`
	Open   float64 `json:"open"`
	High   float64 `json:"high"`
	Low    float64 `json:"low"`
	Close  float64 `json:"close"`
	Volume float64 `json:"volume"`
	Amount float64 `json:"amount,omitempty"`
}

// Valid rejects corrupt candles before they enter a chart or a model.
func (b Bar) Valid() bool {
	_, err := time.Parse(time.DateOnly, b.Date)
	return err == nil && b.Low > 0 && b.High <= 1e7 && b.High >= max(b.Open, b.Close) &&
		b.Low <= min(b.Open, b.Close) && b.Volume >= 0 && b.Volume < 1e15 && b.Amount >= 0 && b.Amount < 1e20
}

type Level struct {
	Price float64 `json:"price"`
	Lots  float64 `json:"lots"`
}

type Quote struct {
	Symbol   string    `json:"symbol"`
	Name     string    `json:"name"`
	At       time.Time `json:"at"`
	Previous float64   `json:"previous"`
	Bar
	Turnover  float64  `json:"turnoverPct"`
	PE        float64  `json:"pe,omitempty"`
	PB        float64  `json:"pb,omitempty"`
	Capital   float64  `json:"marketCapYi,omitempty"`
	LimitUp   float64  `json:"limitUp,omitempty"`
	LimitDown float64  `json:"limitDown,omitempty"`
	Bids      [5]Level `json:"bids"`
	Asks      [5]Level `json:"asks"`
}

// ValidSnapshot accepts a dated zero-volume quote for a suspended stock,
// while requiring actual trades to have internally consistent OHLC bounds.
func (q Quote) ValidSnapshot(symbol string) bool {
	return q.Symbol == symbol && q.Name != "" && len(q.Name) <= 128 && q.Previous > 0 &&
		q.Close >= 0 && q.Volume >= 0 && (q.Volume == 0 || q.Valid()) &&
		!q.At.IsZero() && q.Date == q.At.In(Beijing).Format(time.DateOnly)
}

// Change returns percentage points relative to the vendor's reference price.
func (q Quote) Change() float64 {
	if q.Previous <= 0 || q.Close <= 0 {
		return 0
	}
	return 100 * (q.Close/q.Previous - 1)
}

// Session contains a compact series of [HHMM, price, cumulative shares,
// optional cumulative CNY] arrays. Source precision varies by exchange.
type Session struct {
	Date     string      `json:"date"`
	Previous float64     `json:"previous,omitempty"`
	Points   [][]float64 `json:"points"`
}

// HalfHour is a single unadjusted incremental OHLCV period. It is stored
// locally for time-of-day training only, separate from cumulative minutes.
type HalfHour struct {
	Bar
	End int `json:"end"`
}

// Valid checks both candle bounds and the eight regular session endpoints.
func (p HalfHour) Valid() bool {
	switch p.End {
	case 1000, 1030, 1100, 1130, 1330, 1400, 1430, 1500:
		return p.Bar.Valid()
	}
	return false
}

// History keeps training prices separate from the unadjusted weekly export.
type History struct {
	Symbol    string     `json:"symbol"`
	Source    string     `json:"source"`
	Adjusted  bool       `json:"adjusted"`
	Fetched   time.Time  `json:"fetched"`
	Bars      []Bar      `json:"bars"`
	Raw       []Bar      `json:"raw"`
	RawSource string     `json:"rawSource"`
	Periods   []HalfHour `json:"periods,omitempty"`
}

// Week is the sole data attachment to a research request. Training history,
// previous research, credentials and other subscriptions are deliberately absent.
type Week struct {
	Version      int       `json:"version"`
	From         string    `json:"from"`
	To           string    `json:"to"`
	Saved        time.Time `json:"saved"`
	Timezone     string    `json:"timezone"`
	Units        string    `json:"units"`
	QuoteSource  string    `json:"quoteSource"`
	DailySource  string    `json:"dailySource"`
	MinuteSource string    `json:"minuteSource"`
	Quote        Quote     `json:"quote"`
	Daily        []Bar     `json:"daily"`
	Minutes      []Session `json:"minutes"`
	Warnings     []string  `json:"warnings"`
}

// Source separates the polling cadence of quotes, historical training and bars.
type Source interface {
	Quotes(context.Context, []string) (map[string]Quote, error)
	History(context.Context, string) (History, error)
	Minutes(context.Context, string) ([]Session, error)
}

// MakeWeek restricts observations to seven Beijing calendar dates. It never
// disguises a previous session as today's price during holidays or suspensions.
func MakeWeek(now time.Time, q Quote, h History, sessions []Session, warnings []string) Week {
	now = now.In(Beijing)
	from, to := now.AddDate(0, 0, -6).Format(time.DateOnly), now.Format(time.DateOnly)
	w := Week{Version: 1, From: from, To: to, Saved: now, Timezone: "Asia/Shanghai",
		Units:       "人民币元、股，盘口数量为手，市值为亿元。分钟点 = [时分HHMM,成交价,累计股数,可选累计金额]。日线不复权。",
		QuoteSource: "腾讯财经", DailySource: h.RawSource, MinuteSource: "腾讯财经",
		Quote: q, Daily: []Bar{}, Minutes: []Session{}, Warnings: append([]string{}, warnings...)}
	for _, b := range h.Raw {
		if b.Date >= from && b.Date <= to && b.Date <= q.Date && b.Valid() {
			if b.Date == q.Date && q.Valid() && q.Volume > 0 {
				continue
			}
			w.Daily = append(w.Daily, b)
		}
	}
	if q.Date >= from && q.Date <= to && q.Valid() && q.Volume > 0 {
		w.Daily = append(w.Daily, q.Bar)
	}
	for _, s := range sessions {
		if s.Date < from || s.Date > to || s.Date > q.Date || len(s.Points) == 0 {
			continue
		}
		if s.Date == q.Date {
			t := q.At.In(Beijing)
			hhmm := float64(100*t.Hour() + t.Minute())
			end := len(s.Points)
			for end > 0 && s.Points[end-1][0] > hhmm {
				end--
			}
			s.Points = s.Points[:end]
		}
		if len(s.Points) > 0 {
			w.Minutes = append(w.Minutes, s)
		}
	}
	if len(w.Daily) == 0 {
		w.Warnings = append(w.Warnings, "近 7 个自然日没有可用日线")
	}
	dates := map[string]Session{}
	for _, s := range w.Minutes {
		dates[s.Date] = s
	}
	incomplete := false
	for i, b := range w.Daily {
		s := dates[b.Date]
		n := len(s.Points)
		complete := b.Date < q.Date || q.At.In(Beijing).Hour() >= 15
		if n == 0 || (complete && (n < 240 || s.Points[n-1][0] < 1500)) {
			incomplete = true
			continue
		}
		// A final cumulative turnover is useful on raw daily feeds which
		// provide shares only. It must never be summed over minute rows.
		last := s.Points[n-1]
		if b.Amount == 0 && complete && len(last) == 4 && last[3] > 0 &&
			last[3] >= b.Low*b.Volume*.98 && last[3] <= b.High*b.Volume*1.02 {
			w.Daily[i].Amount = last[3]
		}
		if !complete {
			hhmm := int(last[0])
			end := minutesOfDay(q.At.In(Beijing))
			if end > 690 && end <= 780 {
				end = 690
			}
			if end-(hhmm/100*60+hhmm%100) > 5 {
				w.Warnings = append(w.Warnings, "分时较当前报价滞后，图表可能未更新")
			}
		}
	}
	if incomplete {
		w.Warnings = append(w.Warnings, "部分交易日的分钟序列可能不完整")
	}
	for day := now.AddDate(0, 0, -6); !day.After(now); day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		if date <= q.Date && TradingDay(day) && !slices.ContainsFunc(w.Daily, func(b Bar) bool { return b.Date == date }) {
			w.Warnings = append(w.Warnings, "部分日期没有日线，可能停牌或数据缺失")
			break
		}
	}
	seen := map[string]bool{}
	w.Warnings = slices.DeleteFunc(w.Warnings, func(note string) bool {
		if seen[note] {
			return true
		}
		seen[note] = true
		return false
	})
	return w
}

// ValidateWeek checks compact series loaded from disk before indexing them.
func ValidateWeek(w Week, symbol string) error {
	to, err := time.Parse(time.DateOnly, w.To)
	if w.Version != 1 || !w.Quote.ValidSnapshot(symbol) || len(w.Minutes) > 7 || len(w.Daily) > 7 ||
		err != nil || to.AddDate(0, 0, -6).Format(time.DateOnly) != w.From || w.Timezone != "Asia/Shanghai" ||
		w.Saved.IsZero() || w.Quote.Date > w.To || w.Minutes == nil || w.Daily == nil || w.Warnings == nil {
		return errors.New("行情文件版本、代码或日期不匹配")
	}
	last := ""
	for _, b := range w.Daily {
		if !b.Valid() || b.Date < w.From || b.Date > w.Quote.Date || b.Date <= last {
			return errors.New("日线数据不完整")
		}
		last = b.Date
	}
	last = ""
	at := w.Quote.At.In(Beijing)
	for _, s := range w.Minutes {
		_, err := time.Parse(time.DateOnly, s.Date)
		if err != nil || s.Date < w.From || s.Date > w.Quote.Date || s.Date <= last || len(s.Points) == 0 || len(s.Points) > 400 {
			return errors.New("分钟序列日期或长度异常")
		}
		last = s.Date
		previous := 0.0
		for _, p := range s.Points {
			if len(p) < 3 || len(p) > 4 || p[0] < 900 || p[0] > 1600 || math.Trunc(p[0]) != p[0] || int(p[0])%100 > 59 || p[0] <= previous ||
				(s.Date == w.Quote.Date && int(p[0]) > at.Hour()*100+at.Minute()) || p[1] <= 0 || p[1] > 1e7 || p[2] < 0 || p[2] >= 1e15 || (len(p) == 4 && (p[3] < 0 || p[3] >= 1e20)) {
				return errors.New("分钟序列格式错误")
			}
			previous = p[0]
		}
	}
	return nil
}

// ValidHistory verifies strict ordering, positive candles and bounded counts.
func ValidHistory(h History, symbol string) bool {
	if h.Symbol != symbol || len(h.Bars) > 1000 || len(h.Raw) > 1000 || len(h.Periods) > 3200 {
		return false
	}
	for _, bars := range [][]Bar{h.Bars, h.Raw} {
		for i, b := range bars {
			if !b.Valid() || (i > 0 && b.Date <= bars[i-1].Date) {
				return false
			}
		}
	}
	for i, p := range h.Periods {
		if !p.Valid() || (i > 0 && (p.Date < h.Periods[i-1].Date || (p.Date == h.Periods[i-1].Date && p.End <= h.Periods[i-1].End))) {
			return false
		}
	}
	return len(h.Bars) > 0
}

// FilterBefore drops the current, potentially partial bar and any future rows.
func FilterBefore(bars []Bar, date string) []Bar {
	i, _ := slices.BinarySearchFunc(bars, date, func(b Bar, d string) int { return strings.Compare(b.Date, d) })
	return bars[:i]
}

// Freshness explains when even a plausible last price must be withheld.
func Freshness(now time.Time, q Quote) string {
	now = now.In(Beijing)
	at := q.At.In(Beijing)
	if at.After(now.Add(2 * time.Minute)) {
		return "报价时间晚于本机时间，请检查系统时钟"
	}
	if !q.Valid() || q.Volume <= 0 || q.Previous <= 0 || math.Abs(q.Change()) > 1000 {
		return "尚无有效成交，可能停牌或处于集合竞价"
	}
	expected := ExpectedSession(now)
	if q.Date != expected {
		return fmt.Sprintf("应有 %s 的行情，最新数据为 %s", expected, q.Date)
	}
	closeAt := time.Date(at.Year(), at.Month(), at.Day(), 15, 0, 0, 0, Beijing)
	cutoff := closeAt
	if now.Before(cutoff) {
		cutoff = now
		m := minutesOfDay(now)
		if m >= 690 && m < 780 {
			cutoff = time.Date(now.Year(), now.Month(), now.Day(), 11, 30, 0, 0, Beijing)
		}
	}
	if cutoff.Sub(at) > 5*time.Minute || (now.After(closeAt.Add(5*time.Minute)) && at.Before(closeAt)) {
		return "行情已延迟，等待更新后再计算"
	}
	return ""
}
