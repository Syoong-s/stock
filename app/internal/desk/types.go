// Package desk coordinates the desktop app. All exported DTOs deliberately
// exclude the key, the encrypted credential and raw provider envelopes.
package desk

import (
	"errors"
	"math"
	"slices"
	"time"

	"github.com/Syoong-s/stock/app/internal/market"
	"github.com/Syoong-s/stock/app/internal/model"
	"github.com/Syoong-s/stock/app/internal/research"
)

type Settings struct {
	AI        research.Config `json:"ai"`
	Hours     int             `json:"hours"`
	Auto      bool            `json:"auto"`
	Interval  int             `json:"interval"`
	Threshold int             `json:"threshold"`
	Band      float64         `json:"band"`
	Theme     string          `json:"theme"`
	Font      string          `json:"font"`
	Size      int             `json:"size"`
	RedUp     bool            `json:"redUp"`
}

// Defaults starts in local-only mode. No provider is contacted on startup.
func Defaults() Settings {
	return Settings{AI: research.Config{Provider: "dashscope", BaseURL: research.DashScopeBase, Model: "qwen-plus"},
		Hours: 8, Auto: true, Interval: 30, Threshold: 55, Band: 0.5, Theme: "system", Font: "system", Size: 15, RedUp: true}
}

// Validate enforces the same domains as the desktop controls.
func (s Settings) Validate() error {
	if err := s.AI.Validate(); err != nil {
		return err
	}
	if !slices.Contains([]int{1, 4, 8, 12, 24, 48}, s.Hours) ||
		!slices.Contains([]int{15, 30, 60, 120, 300}, s.Interval) ||
		!slices.Contains([]int{50, 55, 60, 65, 70}, s.Threshold) ||
		!slices.Contains([]float64{0.3, 0.5, 1, 1.5, 2}, s.Band) ||
		!slices.Contains([]string{"system", "light", "dark"}, s.Theme) ||
		!slices.Contains([]string{"system", "yahei", "deng", "song"}, s.Font) ||
		!slices.Contains([]int{14, 15, 16, 17, 18}, s.Size) {
		return errors.New("设置不在允许的范围内")
	}
	return nil
}

type Subscription struct {
	Symbol    string `json:"symbol"`
	Name      string `json:"name"`
	Paused    bool   `json:"paused"`
	LocalOnly bool   `json:"localOnly"`
}

type preferences struct {
	Version  int            `json:"version"`
	Settings Settings       `json:"settings"`
	Secret   string         `json:"protectedKey,omitempty"`
	Watch    []Subscription `json:"watch"`
}

// Summary is the small sidebar representation of a subscription.
type Summary struct {
	Subscription
	Last        float64   `json:"last"`
	Change      float64   `json:"change"`
	Spark       []float64 `json:"spark"`
	Busy        bool      `json:"busy"`
	Researching bool      `json:"researching"`
	Error       string    `json:"error"`
	AIError     string    `json:"aiError"`
	Stale       bool      `json:"stale"`
}

type Outcome struct {
	Date   string  `json:"date"`
	Change float64 `json:"change"`
}

type Entry struct {
	Local         model.Prob `json:"local"`
	ResearchModel string     `json:"researchModel,omitempty"`
	At            time.Time  `json:"at"`
	QuoteAt       time.Time  `json:"quoteAt"`
	Price         float64    `json:"price"`
	Action        string     `json:"action"`
	Prob          model.Prob `json:"prob"`
	AI            bool       `json:"ai"`
	Shift         float64    `json:"shift"`
	Band          float64    `json:"band"`
	Outcome       *Outcome   `json:"outcome,omitempty"`
}

// valid checks cached observations before they enter either a probability
// chart or the per-stock empirical comparison of local and combined scores.
func (e Entry) valid() bool {
	if e.At.IsZero() || e.QuoteAt.IsZero() || e.Price <= 0 || e.Price > 1e7 || e.Band <= 0 || e.Band > 5 || math.Abs(e.Shift) > .05000001 {
		return false
	}
	for _, p := range []model.Prob{e.Local, e.Prob} {
		total := 0.0
		for _, v := range p {
			if v < 0 || v > 1 {
				return false
			}
			total += v
		}
		if math.Abs(total-1) > 1e-7 {
			return false
		}
	}
	if (!e.AI && e.Shift != 0) || math.Abs(e.Prob[0]-e.Local[0]-e.Shift) > 1e-7 || math.Abs(e.Prob[1]-e.Local[1]) > 1e-7 {
		return false
	}
	if e.Outcome != nil {
		if _, err := time.Parse(time.DateOnly, e.Outcome.Date); err != nil || e.Outcome.Date <= e.QuoteAt.In(market.Beijing).Format(time.DateOnly) || e.Outcome.Change <= -100 {
			return false
		}
	}
	return true
}

type Detail struct {
	Summary
	Observed       int              `json:"observed"`
	JournalProblem bool             `json:"journalProblem"`
	Week           *market.Week     `json:"week"`
	Bars           []market.Bar     `json:"bars"`
	Adjusted       bool             `json:"adjusted"`
	Source         string           `json:"source"`
	Forecast       model.Forecast   `json:"forecast"`
	Report         *research.Report `json:"report"`
	Remaining      float64          `json:"remaining"`
	Log            []Entry          `json:"log"`
}

type Board struct {
	Version       string    `json:"version"`
	Now           time.Time `json:"now"`
	Phase         string    `json:"phase"`
	CalendarKnown bool      `json:"calendarKnown"`
	Root          string    `json:"root"`
	Settings      Settings  `json:"settings"`
	KeySet        bool      `json:"keySet"`
	Watch         []Summary `json:"watch"`
	Detail        *Detail   `json:"detail"`
	Problem       string    `json:"problem"`
	Demo          bool      `json:"demo"`
}
