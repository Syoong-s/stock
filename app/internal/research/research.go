// Package research implements a single explicit, auditable research request.
// The model cannot browse local files, execute commands or place orders.
package research

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Syoong-s/stock/app/internal/market"
	"github.com/Syoong-s/stock/app/internal/model"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

//go:embed prompt.txt
var prompt string

const (
	DashScopeBase = "https://dashscope.aliyuncs.com/api/v1"
	OpenAIBase    = "https://api.openai.com/v1"
	MaxAttachment = 256 * 1024
)

type Config struct {
	Provider string `json:"provider"`
	BaseURL  string `json:"baseUrl"`
	Model    string `json:"model"`
}

var modelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,119}$`)
var dashscopeWorkspace = regexp.MustCompile(`^https://[a-z0-9-]+\.[a-z0-9-]+\.maas\.aliyuncs\.com/api/v1$`)

// PublicURL accepts only browser HTTP(S) targets with no credentials, local
// literal addresses, command-line separators or control characters.
func PublicURL(s string) bool {
	if len(s) > 2048 || !utf8.ValidString(s) || strings.ContainsAny(s, "\\\"<>") || strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Opaque != "" {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return false
		}
	}
	ascii, err := idna.Lookup.ToASCII(u.Hostname())
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(ascii, "."))
	if host == "" || !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsGlobalUnicast() && !ip.IsPrivate()
	}
	// Browser URL parsers may interpret numeric labels as abbreviated IPs.
	// Only ordinary DNS names are permitted in this branch.
	last := host[strings.LastIndexByte(host, '.')+1:]
	return len(host) <= 253 && !strings.Contains(host, "..") && len(last) >= 2 && last[0] >= 'a' && last[0] <= 'z'
}

// Validate binds official presets to their vendor. Custom endpoints are
// opt-in and must be configured separately with their own API credential.
func (c Config) Validate() error {
	if !modelPattern.MatchString(c.Model) {
		return errors.New("请输入有效的模型名称")
	}
	if !PublicURL(c.BaseURL) || !strings.HasPrefix(c.BaseURL, "https://") || strings.ContainsAny(c.BaseURL, "?#") || strings.HasSuffix(c.BaseURL, "/") {
		return errors.New("服务地址需为 HTTPS，不能包含参数或末尾斜杠")
	}
	switch c.Provider {
	case "dashscope":
		if c.BaseURL != DashScopeBase && !dashscopeWorkspace.MatchString(c.BaseURL) {
			return errors.New("请输入百炼官方 API 地址或业务空间地址（以 /api/v1 结尾）")
		}
	case "openai":
		if c.BaseURL != OpenAIBase {
			return errors.New("OpenAI 地址不匹配，请使用自定义服务")
		}
	case "custom":
	default:
		return errors.New("请选择支持联网搜索的服务")
	}
	return nil
}

// Endpoint returns the exact recipient of a request for the consent screen.
func (c Config) Endpoint() string {
	if c.Provider == "dashscope" {
		return c.BaseURL + "/services/aigc/text-generation/generation"
	}
	return c.BaseURL + "/responses"
}

type Source struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

type Findings struct {
	CompanyView  string `json:"companyView"`
	GroupView    string `json:"groupView"`
	IndustryView string `json:"industryView"`
	MarketView   string `json:"marketView"`
	Invalidation string `json:"invalidation"`
	ValidHours   int    `json:"validHours"`
	Symbol       string `json:"symbol"`
	Summary      string `json:"summary"`
	Catalyst     string `json:"catalyst"`
	RiskNote     string `json:"riskNote"`
	Uncertainty  string `json:"uncertainty"`
	model.Evidence
}

type Report struct {
	Reference float64   `json:"reference"`
	Config    Config    `json:"config"`
	Created   time.Time `json:"created"`
	Expires   time.Time `json:"expires"`
	QuoteAt   time.Time `json:"quoteAt"`
	Digest    string    `json:"digest"`
	Findings  Findings  `json:"findings"`
	Sources   []Source  `json:"sources"`
}

// Remaining prevents extending the original validity by changing settings.
func (r *Report) Remaining(now time.Time, c Config, hours int) float64 {
	if r == nil || r.Config != c || r.Created.After(now) || !now.Before(r.Expires) {
		return 0
	}
	end := r.Created.Add(time.Duration(hours) * time.Hour)
	if end.After(r.Expires) {
		end = r.Expires
	}
	if !now.Before(end) {
		return 0
	}
	return end.Sub(now).Seconds() / end.Sub(r.Created).Seconds()
}

type Request struct {
	Reference float64   `json:"reference"`
	Config    Config    `json:"config"`
	Endpoint  string    `json:"endpoint"`
	Prompt    string    `json:"prompt"`
	Filename  string    `json:"filename"`
	Data      string    `json:"data"`
	Digest    string    `json:"digest"`
	Symbol    string    `json:"symbol"`
	AsOf      time.Time `json:"asOf"`
	QuoteAt   time.Time `json:"quoteAt"`
}

// Prepare freezes the prompt and exact file bytes before displaying them.
// The same immutable pair is sent if the user confirms while quotes refresh.
func Prepare(c Config, symbol string, data []byte, now time.Time) (Request, error) {
	if err := c.Validate(); err != nil {
		return Request{}, err
	}
	if !market.ValidSymbol(symbol) || len(data) == 0 || len(data) > MaxAttachment {
		return Request{}, errors.New("行情文件缺失、无效或超过 256 KiB")
	}
	var w market.Week
	if json.Unmarshal(data, &w) != nil || market.ValidateWeek(w, symbol) != nil || len(w.Daily) == 0 || w.To != now.In(market.Beijing).Format(time.DateOnly) {
		return Request{}, errors.New("没有有效的近 7 天记录，请先刷新行情")
	}
	now = now.In(market.Beijing)
	name, _ := json.Marshal(w.Quote.Name)
	header := fmt.Sprintf("标的 %s，行情简称 %s。研究截止 %s（北京时间），记录区间 %s 至 %s。\n", symbol, name, now.Format("2006-01-02 15:04:05"), w.From, w.To)
	target := market.NextSession(w.Quote.Date)
	if target == "" {
		target = "报价日之后的首个交易日（请核实交易日历）"
	}
	header += fmt.Sprintf("本次比较基准为 %s 的报价 %.2f 元。所有短期影响均评估至 %s 收盘，请勿按请求发出日另推目标。\n", w.Quote.At.In(market.Beijing).Format(time.DateTime), w.Quote.Close, target)
	return Request{Reference: w.Quote.Close, Config: c, Endpoint: c.Endpoint(), Prompt: header + prompt, Filename: "week.json", Data: string(data),
		Digest: fmt.Sprintf("%x", sha256.Sum256(data)), Symbol: symbol, AsOf: now, QuoteAt: w.Quote.At}, nil
}

type Researcher interface {
	Run(context.Context, Request, string) (Findings, []Source, error)
}

var textFields = []string{"symbol", "summary", "catalyst", "riskNote", "uncertainty", "companyView", "groupView", "industryView", "marketView", "invalidation"}
var numericFields = []string{"company", "group", "industry", "market", "confidence", "risk", "surprise", "pricedIn", "validHours"}

// parseFindings checks shape, duplicate keys, nulls, ranges, identity and
// trailing content even when the provider claims JSON-schema compliance.
func parseFindings(raw, symbol string) (Findings, error) {
	bad := errors.New("AI 返回的字段、代码或数值不符合要求，结果未采用")
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```json") && strings.HasSuffix(raw, "```") {
		raw = strings.TrimSpace(raw[7 : len(raw)-3])
	}
	if len(raw) > 24000 {
		return Findings{}, bad
	}
	d := json.NewDecoder(strings.NewReader(raw))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return Findings{}, bad
	}
	seen := map[string]bool{}
	for d.More() {
		t, err := d.Token()
		k, ok := t.(string)
		if err != nil || !ok || seen[k] {
			return Findings{}, bad
		}
		var v json.RawMessage
		if d.Decode(&v) != nil || bytes.Equal(v, []byte("null")) {
			return Findings{}, bad
		}
		seen[k] = true
	}
	if _, err := d.Token(); err != nil {
		return Findings{}, bad
	}
	if _, err := d.Token(); err != io.EOF {
		return Findings{}, bad
	}
	for _, fields := range [][]string{textFields, numericFields} {
		for _, k := range fields {
			if !seen[k] {
				return Findings{}, bad
			}
		}
	}
	if len(seen) != len(textFields)+len(numericFields) {
		return Findings{}, bad
	}
	var f Findings
	if json.Unmarshal([]byte(raw), &f) != nil || !validFindings(f, symbol) {
		return Findings{}, bad
	}
	return f, nil
}

// validFindings rejects implausible values instead of silently clipping them.
func validFindings(f Findings, symbol string) bool {
	if f.Symbol != symbol || f.ValidHours < 1 || f.ValidHours > 48 || f.PricedIn < 0 || f.PricedIn > 1 || f.Risk < 0 || f.Risk > 1 || f.Confidence < 0 || f.Confidence > 1 {
		return false
	}
	for _, v := range []float64{f.Company, f.Group, f.Industry, f.Market, f.Surprise} {
		if v < -1 || v > 1 {
			return false
		}
	}
	for _, s := range []string{f.Summary, f.Catalyst, f.RiskNote, f.Uncertainty, f.CompanyView, f.GroupView, f.IndustryView, f.MarketView, f.Invalidation} {
		if strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > 500 {
			return false
		}
	}
	return true
}

// Validate also rechecks cached reports when reopening the desktop app.
func (r Report) Validate(symbol string) bool {
	if r.Reference <= 0 || r.Reference > 1e7 || r.Created.IsZero() || r.QuoteAt.IsZero() || r.QuoteAt.After(r.Created.Add(2*time.Minute)) ||
		r.Config.Validate() != nil || !r.Expires.After(r.Created) || !validFindings(r.Findings, symbol) ||
		r.Expires.Sub(r.Created) > time.Duration(r.Findings.ValidHours)*time.Hour || len(r.Sources) == 0 || len(r.Sources) > 16 {
		return false
	}
	for _, s := range r.Sources {
		if !PublicURL(s.URL) || len(s.Title) > 500 {
			return false
		}
	}
	return true
}

// SourceWeight rewards distinct registrable domains rather than many links
// from a single site. This is a diversity proxy, not a verification of truth.
func (r *Report) SourceWeight() float64 {
	sites := map[string]bool{}
	for _, link := range r.Sources {
		u, err := url.Parse(link.URL)
		if err != nil {
			continue
		}
		host := strings.ToLower(u.Hostname())
		if d, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
			host = d
		}
		sites[host] = true
	}
	if len(sites) >= 2 {
		return 1
	}
	if len(sites) == 1 {
		return 0.5
	}
	return 0
}
