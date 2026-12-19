package market

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// fixtureAnnual constructs an original table using the bundled public dates.
func fixtureAnnual() string {
	format := func(md int) string {
		t := time.Date(2026, time.Month(md/100), md%100, 0, 0, 0, 0, Beijing)
		return fmt.Sprintf("%d月%d日（星期%c）", t.Month(), t.Day(), []rune("日一二三四五六")[t.Weekday()])
	}
	var b strings.Builder
	b.WriteString("<strong> 2026年休市安排 </strong><table>")
	for i, name := range []string{"元旦", "春节", "清明节", "劳动节", "端午节", "中秋节", "国庆节"} {
		dates := holidays[2026][i]
		fmt.Fprintf(&b, "<tr><td>%s</td><td>%s至%s休市，其余周末休市。</td></tr>", name, format(dates[0]), format(dates[1]))
	}
	return b.String() + "</table>"
}

// TestAnnualValidation rejects stale pages and plausible partial tables.
func TestAnnualValidation(t *testing.T) {
	src := fixtureAnnual()
	schedule, err := parseAnnual([]byte(src), 2026)
	if err != nil || !slices.Equal(schedule.Ranges, holidays[2026]) || InstallAnnual(schedule) {
		t.Fatal(schedule, err)
	}
	if _, err := parseAnnual([]byte(src), 2027); err == nil {
		t.Fatal("accepted wrong year")
	}
	for _, text := range []string{strings.Replace(src, "星期四", "星期一", 1), strings.Replace(src, "中秋节", "缺失", 1), strings.Replace(src, "10月7日", "10月41日", 1), src[:len(src)/2]} {
		if _, err := parseAnnual([]byte(text), 2026); err == nil {
			t.Fatal("accepted broken table")
		}
	}
	if _, ok := period("元旦1月1日（星期四）休市", 2026); !ok {
		t.Fatal("single day holiday")
	}
	if _, ok := period("元旦2025年12月31日（星期三）至2026年1月2日（星期五）休市", 2026); !ok {
		t.Fatal("year boundary")
	}
	if InstallAnnual(Annual{Year: 2098}) {
		t.Fatal("accepted empty calendar")
	}
}

// TestLiveCalendar compares the live HTML format with the parser on demand.
// In late December the exchange may already show next year's schedule.
func TestLiveCalendar(t *testing.T) {
	if os.Getenv("GUANWEI_LIVE") != "1" {
		t.Skip("set GUANWEI_LIVE=1 to contact the exchange")
	}
	now := time.Now().In(Beijing)
	client := NewFeed()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	data, err := client.get(ctx, "https://www.sse.com.cn/disclosure/dealinstruc/closed/")
	if err != nil {
		t.Fatal(err)
	}
	annual, err := parseAnnual(data, now.Year())
	if err != nil && now.Month() == 12 {
		annual, err = parseAnnual(data, now.Year()+1)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Parsed %d intervals for %d", len(annual.Ranges), annual.Year)
	if expected, ok := holidays[annual.Year]; ok && !slices.Equal(expected, annual.Ranges) {
		t.Error("official holiday schedule changed")
	}
}
