package news

import (
	"strings"
	"testing"
	"time"
)

func day(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestParseUnlocks(t *testing.T) {
	f, err := ParseUnlocks(strings.NewReader(`{"source":"tokenomist","covers_until":"2027-02-01","unlocks":[
 {"asset":"strk","time":"2027-01-15","quantity":127000000,"pct_circulating":"3.1","category":"team"},
 {"asset":"HYPE","time":"2027-01-06T00:00:00Z","pct_circulating":2.5}]}`), "")
	if err != nil || f.Source != "tokenomist" || len(f.Unlocks) != 2 || f.Unlocks[0].Asset != "STRK" || f.Unlocks[0].Quantity != "127000000" ||
		!f.From.Equal(day("2027-01-06")) || !f.Until.Equal(day("2027-02-01")) || f.Unlocks[1].Quantity != "" {
		t.Fatalf("%+v %v", f, err)
	}
	f, err = ParseUnlocks(strings.NewReader("\xef\xbb\xbfasset,time,quantity,pct_circulating,category\nSTRK,2027-01-15,127000000,,team\nOP,2027-01-31,31340000,1.7,\n"), "manual")
	if err != nil || f.Source != "manual" || len(f.Unlocks) != 2 || f.Unlocks[1].PctCirculating != "1.7" || !f.Until.Equal(day("2027-01-31")) {
		t.Fatalf("%+v %v", f, err)
	}
	for in, want := range map[string]string{
		`{"source":"x","unlocks":[]}`:                                                                                                "1 to 10000 events",
		`{"source":"x","unlocks":[{"asset":"OP","time":"2027-01-01"}]}`:                                                              "quantity or pct_circulating",
		`{"source":"x","unlocks":[{"asset":"OP","time":"2027-01-01","pct_circulating":101}]}`:                                        "pct_circulating",
		`{"source":"x","unlocks":[{"asset":"OP","time":"2027-01-01","quantity":-5}]}`:                                                "quantity",
		`{"source":"x","unlocks":[{"asset":"OP-USDT","time":"2027-01-01","quantity":5}]}`:                                            "asset",
		`{"source":"x","unlocks":[{"asset":"OP","time":"soon","quantity":5}]}`:                                                       "time",
		`{"source":"x","covers_until":"2026-01-01","unlocks":[{"asset":"OP","time":"2027-01-01","quantity":5}]}`:                     "enclose",
		`{"source":"x","unlocks":[{"asset":"OP","time":"2027-01-01","quantity":5},{"asset":"op","time":"2027-01-01","quantity":6}]}`: "duplicate",
		`{"source":"x","extra":1,"unlocks":[{"asset":"OP","time":"2027-01-01","quantity":5}]}`:                                       "invalid unlock JSON",
		"asset,quantity\nOP,5\n": "header",
		"asset,time,quantity,source\nOP,2027-01-01,5,a\nARB,2027-01-02,5,b\n": "one source",
	} {
		if _, err := ParseUnlocks(strings.NewReader(in), "x"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", in, err)
		}
	}
	if _, err := ParseUnlocks(strings.NewReader(`{"source":"X Y","unlocks":[{"asset":"OP","time":"2027-01-01","quantity":1}]}`), ""); err == nil || !strings.Contains(err.Error(), "name the source") {
		t.Fatal(err)
	}
	if _, err := ParseUnlocks(strings.NewReader(`{"source":"a","unlocks":[{"asset":"OP","time":"2027-01-01","quantity":5}]}`), "b"); err == nil {
		t.Fatal("source mismatch accepted")
	}
}

func TestUnlockCalendar(t *testing.T) {
	path := t.TempDir() + "/news.db"
	s, err := Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	// Schema 2 reads as an unchecked, empty calendar.
	cal, err := s.Unlocks(t.Context(), nil, day("2027-01-01"), day("2027-01-31"))
	if err != nil || cal.Checked || len(cal.Unlocks) != 0 {
		t.Fatal(cal, err)
	}
	now := day("2026-12-21")
	imp := func(src, body string) UnlockImport {
		t.Helper()
		f, err := ParseUnlocks(strings.NewReader(body), src)
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.ImportUnlocks(t.Context(), f, now)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	imp("alpha", "asset,time,quantity,pct_circulating\nSTRK,2027-01-15,127000000,3.1\nHYPE,2027-01-06,,2.5\nOP,2027-01-31,31340000,1.7\nARB,2027-01-16,92650000,2.1\n")
	// beta agrees on STRK within 5 %, disagrees on OP, tracks HYPE but misses
	// this one, and does not track ARB.
	imp("beta", `{"source":"beta","covers_from":"2027-01-01","covers_until":"2027-02-28","unlocks":[
 {"asset":"STRK","time":"2027-01-16","quantity":125000000},
 {"asset":"OP","time":"2027-01-31","quantity":40000000},
 {"asset":"HYPE","time":"2027-02-20","pct_circulating":2.4}]}`)
	cal, err = s.Unlocks(t.Context(), nil, day("2027-01-05"), day("2027-01-31"))
	if err != nil || !cal.Checked || len(cal.Sources) != 2 {
		t.Fatalf("%+v %v", cal, err)
	}
	got := map[string]Unlock{}
	for _, u := range cal.Unlocks {
		got[u.Asset+"/"+u.Source] = u
	}
	if len(cal.Unlocks) != 6 || got["STRK/alpha"].Conflict || got["STRK/beta"].Conflict || got["ARB/alpha"].Conflict ||
		!got["OP/alpha"].Conflict || !got["OP/beta"].Conflict || !got["HYPE/alpha"].Conflict || got["HYPE/alpha"].ConflictWith[0] != "beta" {
		t.Fatalf("%+v", cal.Unlocks)
	}
	// alpha covers January only: February is checked by beta alone.
	if cal, _ := s.Unlocks(t.Context(), []string{"hype"}, day("2027-02-01"), day("2027-02-25")); !cal.Checked || len(cal.Unlocks) != 1 || cal.Unlocks[0].Conflict {
		t.Fatalf("%+v", cal)
	}
	if cal, _ := s.Unlocks(t.Context(), nil, day("2027-02-01"), day("2027-03-15")); cal.Checked {
		t.Fatal("window beyond every source claimed checked")
	}
	// A new alpha file replaces alpha's events in its period only.
	if r := imp("alpha", "asset,time,quantity\nOP,2027-01-31,40000000\n"); r.Replaced != 1 || r.Imported != 1 {
		t.Fatalf("%+v", r)
	}
	cal, _ = s.Unlocks(t.Context(), []string{"OP"}, day("2027-01-05"), day("2027-01-31"))
	if len(cal.Unlocks) != 2 || cal.Unlocks[0].Conflict || cal.Unlocks[1].Conflict {
		t.Fatalf("%+v", cal.Unlocks)
	}
	s.Close()
	// Schema 3 opens read-only, and collection keeps working.
	ro, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if cal, err := ro.Unlocks(t.Context(), []string{"STRK"}, day("2027-01-01"), day("2027-01-31")); err != nil || len(cal.Unlocks) != 2 {
		t.Fatal(cal, err)
	}
	ro.Close()
	if rw, err := Open(path, true); err != nil {
		t.Fatal(err)
	} else {
		rw.Close()
	}
}
