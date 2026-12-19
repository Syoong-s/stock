package market

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"
)

// Annual is a minimal cache of date ranges in MMDD notation. Only the
// current year of the official SSE table is considered on a network refresh.
type Annual struct {
	Year   int      `json:"year"`
	Ranges [][2]int `json:"ranges"`
}

var calendars sync.Map // int year -> immutable [][2]int
var datePattern = regexp.MustCompile(`(?:(20[0-9]{2})年)?([0-9]{1,2})月([0-9]{1,2})日（星期([日一二三四五六])）`)

// rangesFor always prefers the edition shipped with the application.
func rangesFor(year int) [][2]int {
	if r, ok := holidays[year]; ok {
		return r
	}
	if r, ok := calendars.Load(year); ok {
		return r.([][2]int)
	}
	return nil
}

// valid checks the order and plausible duration of the published ranges.
// Year-specific spelling changes fail closed if dates become ambiguous.
func (a Annual) valid() bool {
	if a.Year < 2025 || a.Year > 2100 || len(a.Ranges) < 6 || len(a.Ranges) > 7 || a.Ranges[0][0] != 101 {
		return false
	}
	prev := 0
	for _, r := range a.Ranges {
		if r[0] <= prev || r[0] > r[1] || r[1] > 1231 {
			return false
		}
		var dates [2]time.Time
		for i, md := range r {
			d := time.Date(a.Year, time.Month(md/100), md%100, 0, 0, 0, 0, Beijing)
			if int(d.Month())*100+d.Day() != md || d.Year() != a.Year {
				return false
			}
			dates[i] = d
		}
		if dates[1].Sub(dates[0]) > 12*24*time.Hour {
			return false
		}
		prev = r[1]
	}
	return a.Ranges[len(a.Ranges)-1][0] >= 920 && prev <= 1015 && prev >= 1001
}

// InstallAnnual makes a verified downloaded schedule visible to polling
// and quote freshness checks without modifying any built-in year.
func InstallAnnual(a Annual) bool {
	if !a.valid() || holidays[a.Year] != nil {
		return false
	}
	calendars.Store(a.Year, slices.Clone(a.Ranges))
	return true
}

// calendarText extracts plain table text without executing page scripts.
func calendarText(n *html.Node) string {
	var text strings.Builder
	for item := range n.Descendants() {
		if item.Type == html.TextNode {
			text.WriteString(item.Data)
		}
	}
	return strings.Join(strings.Fields(text.String()), "")
}

// period parses only dates before the first closure marker. Statements
// about make-up Sundays and the reopening date must not become closures.
func period(row string, year int) ([2]int, bool) {
	var pair [2]int
	before, _, ok := strings.Cut(row, "休市")
	dates := datePattern.FindAllStringSubmatch(before, -1)
	if !ok || len(dates) < 1 || len(dates) > 2 || strings.Count(before, "月") != len(dates) || (len(dates) == 2 && !strings.Contains(before, "至")) {
		return pair, false
	}
	for i, parts := range dates {
		y := year
		if parts[1] != "" {
			y, _ = strconv.Atoi(parts[1])
		}
		m, _ := strconv.Atoi(parts[2])
		d, _ := strconv.Atoi(parts[3])
		day := time.Date(y, time.Month(m), d, 0, 0, 0, 0, Beijing)
		if int(day.Month()) != m || day.Day() != d || string([]rune("日一二三四五六")[day.Weekday()]) != parts[4] {
			return pair, false
		}
		pair[i] = m*100 + d
		if y != year {
			if i != 0 || len(dates) != 2 || y != year-1 || m != 12 || d < 29 {
				return pair, false
			}
			pair[i] = 101
		}
	}
	if len(dates) == 1 {
		pair[1] = pair[0]
	}
	return pair, true
}

// parseAnnual requires an unambiguous year heading, the seven named
// holidays, weekday checks, and a complete, ordered calendar table.
func parseAnnual(data []byte, year int) (Annual, error) {
	bad := errors.New("未找到可核验的本年度休市表")
	a := Annual{Year: year}
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return Annual{}, bad
	}
	heading := strconv.Itoa(year) + "年休市安排"
	found := false
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		if !found {
			found = n.Data == "strong" && calendarText(n) == heading
			continue
		}
		if n.Data != "table" {
			continue
		}
		all := calendarText(n)
		for _, name := range []string{"元旦", "春节", "清明节", "劳动节", "端午节", "中秋节", "国庆节"} {
			if !strings.Contains(all, name) {
				return Annual{}, bad
			}
		}
		for item := range n.Descendants() {
			if item.Type != html.ElementNode || item.Data != "tr" {
				continue
			}
			row := calendarText(item)
			pair, ok := period(row, year)
			if !ok {
				return Annual{}, bad
			}
			a.Ranges = append(a.Ranges, pair)
		}
		if a.valid() {
			return a, nil
		}
		return Annual{}, bad
	}
	return Annual{}, bad
}

// Calendar requests just the official schedule page. The URL carries no
// stock symbols, account details, search terms or application identifiers.
func (f *PublicFeed) Calendar(ctx context.Context, year int) (Annual, error) {
	b, err := f.get(ctx, "https://www.sse.com.cn/disclosure/dealinstruc/closed/")
	if err != nil {
		return Annual{}, err
	}
	return parseAnnual(b, year)
}
