package store

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/Syoong-s/stock/app/internal/market"
)

// observation builds a snapshot with a known five-level price ladder.
func observation(date string) market.Week {
	at, _ := time.ParseInLocation(time.DateOnly, date, market.Beijing)
	at = at.Add(15 * time.Hour)
	q := market.Quote{Symbol: "sz000001", Name: "测试", At: at, Previous: 10, Bar: market.Bar{Date: date, Open: 10, High: 11, Low: 9, Close: 10, Volume: 50000}}
	q.Bids[4] = market.Level{Price: 9.95, Lots: 12}
	return market.MakeWeek(at, q, market.History{}, nil, nil)
}

// TestQuoteJournal retains revisions to a single timestamp, suppresses
// duplicates across process restarts and rotates exactly seven dates.
func TestQuoteJournal(t *testing.T) {
	f := Files{Root: t.TempDir()}
	var j Journal
	w := observation("2026-12-11")
	if err := f.Observe(&j, w, false); err != nil || j.Count != 0 {
		t.Fatal("offline insert", err)
	}
	for i := 0; i < 3; i++ {
		j = Journal{}
		if err := f.Observe(&j, w, true); err != nil || j.Count != 1 {
			t.Fatal("duplicate", err, j.Count)
		}
	}
	w.Quote.Bids[4].Lots = 14
	if err := f.Observe(&j, w, true); err != nil || j.Count != 2 {
		t.Fatal("missing correction", err)
	}
	w = observation("2026-12-14")
	if err := f.Observe(&j, w, true); err != nil || j.Count != 3 {
		t.Fatal("new date", err)
	}
	w = observation("2026-12-17")
	if err := f.Observe(&j, w, true); err != nil || j.Count != 4 {
		t.Fatal("included left boundary", err, j.Count)
	}
	w = observation("2026-12-18")
	if err := f.Observe(&j, w, false); err != nil || j.Count != 2 {
		t.Fatal("expired dates kept", err, j.Count)
	}
	if err := f.Observe(&j, w, true); err != nil || j.Count != 3 {
		t.Fatal("new quote", err)
	}
	raw, err := f.Bytes(w.Quote.Symbol, Quotes)
	if err != nil || bytes.Contains(raw, []byte("2026-12-11")) || bytes.Count(raw, []byte{'\n'}) != 3 {
		t.Fatal("bad rotation", err)
	}
	for line := range bytes.Lines(raw) {
		var q market.Quote
		if json.Unmarshal(line, &q) != nil || q.Bids[4] != w.Quote.Bids[4] {
			t.Fatal("missing fifth bid")
		}
	}
	if err = f.Purge(w.Quote.Symbol); err != nil {
		t.Fatal(err)
	}
	if _, err = f.Bytes(w.Quote.Symbol, Quotes); !os.IsNotExist(err) {
		t.Fatal("local history retained after explicit deletion")
	}
}

// TestInterruptedObservation permits repair of an incomplete last write.
// A malformed committed line and another ticker's data remain untouched.
func TestInterruptedObservation(t *testing.T) {
	f := Files{Root: t.TempDir()}
	var j Journal
	w := observation("2026-12-18")
	if err := f.Observe(&j, w, true); err != nil {
		t.Fatal(err)
	}
	path, _ := f.Path(w.Quote.Symbol, Quotes)
	raw, _ := os.ReadFile(path)
	for _, suffix := range []string{"{", "{\"symbol\":"} {
		if err := os.WriteFile(path, append(bytes.Clone(raw), suffix...), 0600); err != nil {
			t.Fatal(err)
		}
		if err := f.Observe(&j, w, true); err != nil || j.Count != 1 {
			t.Fatal("interrupted line", err)
		}
		if data, _ := os.ReadFile(path); !bytes.Equal(data, raw) {
			t.Fatal("changed intact data")
		}
	}
	for _, bad := range [][]byte{[]byte("invalid\n"), []byte("unrelated text"), bytes.Replace(raw, []byte("sz000001"), []byte("sh600519"), 1)} {
		if err := os.WriteFile(path, bad, 0600); err != nil {
			t.Fatal(err)
		}
		j = Journal{}
		if err := f.Observe(&j, w, true); err == nil {
			t.Fatal("accepted damaged or unrelated journal")
		}
		if got, _ := os.ReadFile(path); !bytes.Equal(got, bad) {
			t.Fatal("overwrote invalid data")
		}
	}
}
