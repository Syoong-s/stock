package market

import "time"

// The SSE calendar is published annually. Outside the documented years we
// poll on weekdays but still require an appropriately dated live quote.
var holidays = map[int][][2]int{
	2025: {{101, 101}, {128, 204}, {404, 406}, {501, 505}, {531, 602}, {1001, 1008}},
	2026: {{101, 103}, {215, 223}, {404, 406}, {501, 505}, {619, 621}, {925, 927}, {1001, 1007}},
}

// CalendarKnown reports whether the year has an exchange holiday table.
func CalendarKnown(t time.Time) bool {
	ok := rangesFor(t.In(Beijing).Year()) != nil
	return ok
}

// TradingDay excludes weekends even when they are government make-up workdays.
func TradingDay(t time.Time) bool {
	t = t.In(Beijing)
	if t.Weekday() == time.Saturday || t.Weekday() == time.Sunday {
		return false
	}
	md := 100*int(t.Month()) + t.Day()
	for _, r := range rangesFor(t.Year()) {
		if md >= r[0] && md <= r[1] {
			return false
		}
	}
	return true
}

// minutesOfDay converts a local timestamp into a comparable minute offset.
func minutesOfDay(t time.Time) int { return 60*t.Hour() + t.Minute() }

// ExpectedSession identifies the last session with an expected equity print.
func ExpectedSession(now time.Time) string {
	d := now.In(Beijing)
	if minutesOfDay(d) < 565 {
		d = d.AddDate(0, 0, -1)
	}
	for !TradingDay(d) {
		d = d.AddDate(0, 0, -1)
	}
	return d.Format(time.DateOnly)
}

// NextSession returns a target only when every intervening date has a
// verified calendar, including across New Year. Unknown dates stay blank.
func NextSession(quoteDate string) string {
	day, err := time.ParseInLocation(time.DateOnly, quoteDate, Beijing)
	if err != nil {
		return ""
	}
	for d := day.AddDate(0, 0, 1); CalendarKnown(d); d = d.AddDate(0, 0, 1) {
		if TradingDay(d) {
			return d.Format(time.DateOnly)
		}
	}
	return ""
}

// Phase also covers the short tail after the auction to collect final bars.
func Phase(now time.Time) string {
	now = now.In(Beijing)
	if !TradingDay(now) {
		return "休市"
	}
	switch m := minutesOfDay(now); {
	case m < 555:
		return "盘前"
	case m < 570:
		return "开盘竞价"
	case m <= 690:
		return "交易中"
	case m < 780:
		return "午间休市"
	case m < 897:
		return "交易中"
	case m < 900:
		return "收盘竞价"
	case m <= 930:
		return "盘后"
	default:
		return "已收盘"
	}
}

// Polling collects auction data, a late morning update and the post-close tail.
func Polling(now time.Time) bool {
	if !TradingDay(now) {
		return false
	}
	m := minutesOfDay(now.In(Beijing))
	return (m >= 555 && m <= 692) || (m >= 780 && m <= 932)
}
