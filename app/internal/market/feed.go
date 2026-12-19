package market

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// PublicFeed uses public, best-effort endpoints with bounded responses.
// It does not promise exchange-level real time or a redistribution licence.
type PublicFeed struct{ Client *http.Client }

var errConnection = errors.New("行情服务连接失败，请检查网络或代理")

// NewFeed bounds per-request latency and disallows redirects to another feed.
func NewFeed() *PublicFeed {
	return &PublicFeed{Client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// get limits memory and never returns a remote error page to the UI.
func (f *PublicFeed) get(ctx context.Context, address string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Guanwei (desktop watchlist)")
	resp, err := f.Client.Do(req)
	if err != nil {
		return nil, errConnection
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("行情服务暂不可用（HTTP %d）", resp.StatusCode)
	}
	const limit = 3 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(body) > limit {
		return nil, errors.New("行情数据不完整或超过大小限制")
	}
	return body, nil
}

// number tolerates missing optional vendor fields, never NaN or infinity.
func number(raw string) float64 {
	x, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(x) || math.IsInf(x, 0) || math.Abs(x) > 1e20 {
		return 0
	}
	return x
}

// lotScale normalizes the Tencent STAR-board exception. If amount and average
// price are available they take priority over the prefix convention.
func lotScale(symbol string, price, volume, amount float64) float64 {
	if amount > 0 && volume > 0 && price > 0 {
		ratio := amount / (price * volume)
		if ratio > 0.3 && ratio < 3 {
			return 1
		}
		if ratio > 30 && ratio < 300 {
			return 100
		}
	}
	if strings.HasPrefix(symbol, "sh68") {
		return 1
	}
	return 100
}

// parseQuote extracts a fixed subset of the Tencent tilde protocol by index.
func parseQuote(symbol string, v []string) (Quote, bool) {
	if !ValidSymbol(symbol) || len(v) < 39 || v[2] != symbol[2:] || len(v[30]) != 14 {
		return Quote{}, false
	}
	name := strings.TrimSpace(v[1])
	if name == "" || strings.IndexFunc(name, unicode.IsControl) >= 0 || utf8.RuneCountInString(name) > 30 {
		return Quote{}, false
	}
	at, err := time.ParseInLocation("20060102150405", v[30], Beijing)
	if err != nil {
		return Quote{}, false
	}
	field := func(i int) float64 {
		if i < len(v) {
			return number(v[i])
		}
		return 0
	}
	amount := field(37) * 10000
	if tuple := strings.Split(v[35], "/"); len(tuple) == 3 && number(tuple[2]) > 0 {
		amount = number(tuple[2])
	}
	volume := field(6)
	volume *= lotScale(symbol, field(3), volume, amount)
	q := Quote{Symbol: symbol, Name: name, At: at, Previous: field(4),
		Bar:      Bar{Date: at.Format(time.DateOnly), Open: field(5), Close: field(3), High: field(33), Low: field(34), Volume: volume, Amount: amount},
		Turnover: field(38), PE: field(39), Capital: field(45), PB: field(46), LimitUp: field(47), LimitDown: field(48)}
	if q.Previous <= 0 || q.Close < 0 || q.Volume < 0 || q.Amount < 0 || (q.Volume > 0 && !q.Valid()) {
		return Quote{}, false
	}
	for i := range q.Bids {
		q.Bids[i] = Level{field(9 + i*2), field(10 + i*2)}
		q.Asks[i] = Level{field(19 + i*2), field(20 + i*2)}
	}
	return q, true
}

// decodeQuotes accepts only requested symbols and matching inner tickers.
func decodeQuotes(body []byte, symbols []string) map[string]Quote {
	if !utf8.Valid(body) {
		body, _ = simplifiedchinese.GB18030.NewDecoder().Bytes(body)
	}
	out := map[string]Quote{}
	for _, line := range strings.Split(string(body), ";") {
		left, right, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || !strings.HasPrefix(left, "v_") {
			continue
		}
		symbol := strings.TrimPrefix(left, "v_")
		if !slices.Contains(symbols, symbol) {
			continue
		}
		v := strings.Split(strings.Trim(right, "\""), "~")
		if q, ok := parseQuote(symbol, v); ok {
			out[symbol] = q
		}
	}
	return out
}

// Quotes batches multiple stocks into one request to reduce traffic.
func (f *PublicFeed) Quotes(ctx context.Context, symbols []string) (map[string]Quote, error) {
	if len(symbols) == 0 || len(symbols) > 60 {
		return nil, errors.New("单次查询数量无效")
	}
	for _, s := range symbols {
		if !ValidSymbol(s) {
			return nil, errors.New("股票代码无效")
		}
	}
	body, err := f.get(ctx, "https://qt.gtimg.cn/q="+strings.Join(symbols, ","))
	if err != nil {
		// A connectivity failure at the batch host can leave the minute
		// service reachable. Do not retry HTTP denials or rate limits.
		if errors.Is(err, errConnection) && ctx.Err() == nil {
			if alternative := f.sessionQuotes(ctx, symbols); len(alternative) > 0 {
				return alternative, nil
			}
		}
		return nil, err
	}
	quotes := decodeQuotes(body, symbols)
	if len(quotes) == 0 {
		return nil, errors.New("未查到有效报价，请核对股票代码或稍后重试")
	}
	return quotes, nil
}

const minuteURL = "https://web.ifzq.gtimg.cn/appstock/app/day/query?code="

// sessionQuotes reads the snapshot already present in the minute endpoint.
// A short shared deadline and a small worker pool bound outage overhead.
func (f *PublicFeed) sessionQuotes(ctx context.Context, symbols []string) map[string]Quote {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	results := make([]Quote, len(symbols))
	jobs := make(chan int, len(symbols))
	for i := range symbols {
		jobs <- i
	}
	close(jobs)
	var group sync.WaitGroup
	for range min(3, len(symbols)) {
		group.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				code := symbols[i]
				d, err := f.tencent(ctx, minuteURL+code, code)
				if err != nil {
					continue
				}
				var fields []string
				if json.Unmarshal(d.Snapshots[code], &fields) != nil {
					continue
				}
				if q, ok := parseQuote(code, fields); ok {
					results[i] = q
				}
			}
		})
	}
	group.Wait()
	out := make(map[string]Quote)
	for _, q := range results {
		if q.Symbol != "" {
			out[q.Symbol] = q
		}
	}
	return out
}

type seriesDay struct {
	Date     string   `json:"date"`
	Previous string   `json:"prec"`
	Data     []string `json:"data"`
}
type tencentData struct {
	Snapshots map[string]json.RawMessage `json:"qt"`
	Sessions  []seriesDay                `json:"data"`
	QFQ       [][]json.RawMessage        `json:"qfqday"`
	Day       [][]json.RawMessage        `json:"day"`
}

// tencent parses the envelope using the requested ticker as the only key.
func (f *PublicFeed) tencent(ctx context.Context, address, symbol string) (tencentData, error) {
	body, err := f.get(ctx, address)
	if err != nil {
		return tencentData{}, err
	}
	var shell struct {
		Code int                    `json:"code"`
		Data map[string]tencentData `json:"data"`
	}
	if json.Unmarshal(body, &shell) != nil || shell.Code != 0 {
		return tencentData{}, errors.New("行情服务返回了未知格式")
	}
	d, ok := shell.Data[symbol]
	if !ok {
		return d, errors.New("行情缺少对应股票")
	}
	return d, nil
}

// parseSession preserves the post-close prints and cumulative volume. Gaps
// are not forward-filled and absent amounts remain absent (common on BSE).
func parseSession(day seriesDay, symbol string) (Session, bool) {
	date, err := time.Parse("20060102", day.Date)
	if err != nil {
		return Session{}, false
	}
	s := Session{Date: date.Format(time.DateOnly), Previous: number(day.Previous)}
	previous := 0
	for _, line := range day.Data {
		v := strings.Fields(line)
		if len(v) < 3 {
			continue
		}
		m, err := strconv.Atoi(v[0])
		price, vol := number(v[1]), number(v[2])
		if err != nil || m <= previous || m < 900 || m > 1600 || m%100 > 59 || price <= 0 || vol < 0 {
			continue
		}
		previous = m
		amount := 0.0
		if len(v) > 3 {
			amount = number(v[3])
		}
		point := []float64{float64(m), price, vol * lotScale(symbol, price, vol, amount)}
		if amount > 0 {
			point = append(point, amount)
		}
		s.Points = append(s.Points, point)
	}
	return s, len(s.Points) > 0 && len(s.Points) <= 400
}

// Minutes downloads up to five sessions, sufficient for a seven-calendar-day
// window in a Monday–Friday market, then orders them chronologically.
func (f *PublicFeed) Minutes(ctx context.Context, symbol string) ([]Session, error) {
	if !ValidSymbol(symbol) {
		return nil, errors.New("股票代码无效")
	}
	d, err := f.tencent(ctx, minuteURL+symbol, symbol)
	if err != nil {
		return nil, err
	}
	var out []Session
	for _, day := range d.Sessions {
		if s, ok := parseSession(day, symbol); ok {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b Session) int { return cmp.Compare(a.Date, b.Date) })
	out = slices.CompactFunc(out, func(a, b Session) bool { return a.Date == b.Date })
	if len(out) == 0 {
		return nil, errors.New("未取得分钟数据")
	}
	return out, nil
}

// normalizeBars excludes non-positive adjusted prices and duplicate sessions.
func normalizeBars(rows []Bar) []Bar {
	rows = slices.DeleteFunc(rows, func(b Bar) bool { return !b.Valid() || b.Volume <= 0 })
	slices.SortFunc(rows, func(a, b Bar) int { return cmp.Compare(a.Date, b.Date) })
	return slices.CompactFunc(rows, func(a, b Bar) bool { return a.Date == b.Date })
}

// tencentDaily handles the optional corporate-action object after field 6.
func (f *PublicFeed) tencentDaily(ctx context.Context, symbol, adjust string) ([]Bar, error) {
	d, err := f.tencent(ctx, "https://web.ifzq.gtimg.cn/appstock/app/fqkline/get?param="+symbol+",day,,,600,"+adjust, symbol)
	if err != nil {
		return nil, err
	}
	rows := d.Day
	if adjust == "qfq" {
		rows = d.QFQ
	}
	var bars []Bar
	for _, r := range rows {
		if len(r) < 6 {
			continue
		}
		field := func(i int) string { return string(bytes.Trim(r[i], "\"")) }
		bars = append(bars, Bar{Date: field(0), Open: number(field(1)), Close: number(field(2)), High: number(field(3)), Low: number(field(4)), Volume: number(field(5)) * lotScale(symbol, 0, 0, 0)})
	}
	return normalizeBars(bars), nil
}

type sinaRow struct{ Day, Open, High, Low, Close, Volume string }

// candle converts prices and share counts without a lot multiplier.
func (r sinaRow) candle(date string) Bar {
	return Bar{Date: date, Open: number(r.Open), High: number(r.High), Low: number(r.Low), Close: number(r.Close), Volume: number(r.Volume)}
}

// sinaRows fetches fixed daily or intraday periods including for BSE stocks.
func (f *PublicFeed) sinaRows(ctx context.Context, symbol, period string) ([]sinaRow, error) {
	body, err := f.get(ctx, "https://money.finance.sina.com.cn/quotes_service/api/json_v2.php/CN_MarketData.getKLineData?symbol="+symbol+"&scale="+period)
	if err != nil {
		return nil, err
	}
	var rows []sinaRow
	if json.Unmarshal(body, &rows) != nil {
		return nil, errors.New("K 线数据格式异常")
	}
	return rows, nil
}

// sinaDaily uses shares natively. This endpoint also covers BSE symbols
// whose other source may return only one row.
func (f *PublicFeed) sinaDaily(ctx context.Context, symbol string) ([]Bar, error) {
	rows, err := f.sinaRows(ctx, symbol, "240&ma=no&datalen=600")
	if err != nil {
		return nil, err
	}
	var out []Bar
	for _, r := range rows {
		out = append(out, r.candle(r.Day))
	}
	return normalizeBars(out), nil
}

// halfHours is optional. Decline ambiguous or out-of-order observations
// instead of fabricating missing intervals in the training set.
func (f *PublicFeed) halfHours(ctx context.Context, symbol string) []HalfHour {
	rows, err := f.sinaRows(ctx, symbol, "30&ma=no&datalen=3200")
	if err != nil || len(rows) > 3200 {
		return nil
	}
	out := make([]HalfHour, 0, len(rows))
	var prev time.Time
	for _, r := range rows {
		t, err := time.ParseInLocation(time.DateTime, r.Day, Beijing)
		if err != nil || t.Second() != 0 || !t.After(prev) {
			return nil
		}
		prev = t
		p := HalfHour{Bar: r.candle(t.Format(time.DateOnly)), End: t.Hour()*100 + t.Minute()}
		if p.Valid() {
			out = append(out, p)
		}
	}
	return out
}

// History obtains raw records for the export, plus forward-adjusted candles
// when available. It never silently labels raw fallback data as adjusted.
func (f *PublicFeed) History(ctx context.Context, symbol string) (History, error) {
	if !ValidSymbol(symbol) {
		return History{}, errors.New("股票代码无效")
	}
	h := History{Symbol: symbol, RawSource: "新浪财经"}
	raw, err := f.sinaDaily(ctx, symbol)
	if err != nil || len(raw) == 0 {
		h.RawSource = "腾讯财经"
		raw, _ = f.tencentDaily(ctx, symbol, "")
	}
	if len(raw) == 0 {
		return History{}, errors.New("暂时无法取得日线，请稍后刷新")
	}
	h.Bars = raw
	// Keep previous closes available for resolving local predictions after a
	// long offline period, without sending them in the weekly attachment.
	h.Raw = raw
	h.Source = h.RawSource
	if !strings.HasPrefix(symbol, "bj") {
		adjusted, err := f.tencentDaily(ctx, symbol, "qfq")
		if err == nil && len(adjusted) > 0 && len(adjusted) >= min(len(raw), 200) && adjusted[len(adjusted)-1].Date >= raw[len(raw)-1].Date {
			h.Bars = adjusted
			h.Source = "腾讯财经"
			h.Adjusted = true
		}
	}
	if len(h.Bars) >= 221 {
		// Failure of the optional intraday series must not prevent a valid
		// daily history from being used.
		optional, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		h.Periods = f.halfHours(optional, symbol)
	}
	h.Fetched = time.Now().In(Beijing)
	return h, nil
}
