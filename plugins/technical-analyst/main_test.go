package main

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func weeks(n int) input {
	cutoff := time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC)
	in := input{AsOf: "2027-01-04", Direction: "CROWDED_LONG"}
	for i := range n {
		date := cutoff.AddDate(0, 0, -1-7*i)
		in.Bars = append(in.Bars, object{"date": date.Format(time.DateOnly), "open": json.Number("100"),
			"high": json.Number("110"), "low": json.Number("90"), "close": json.Number("100")})
	}
	return in
}

func TestBoundaries(t *testing.T) {
	for _, n := range []int{29, 30, 52, 53} {
		for _, dir := range []string{"CROWDED_LONG", "CROWDED_SHORT"} {
			in := weeks(n)
			in.Direction = dir
			in.Bars = append(in.Bars, object{"date": "2027-01-04"}, object{"date": "2027-01-11"})
			r, err := analyze(in)
			if err != nil || r["weekly_bars_used"] != n || r["last_completed_week"] != "2026-12-28" {
				t.Fatal(r, err)
			}
			if n == 29 {
				if r["checks"] != nil {
					t.Fatal(r)
				}
				continue
			}
			if r["verdict_reason"] != "no_reversal_evidence" {
				t.Fatal(r)
			}
			closePrice, stop := "89", 112.0
			if dir == "CROWDED_SHORT" {
				closePrice, stop = "111", 88
			}
			in.Bars[0]["high"], in.Bars[0]["low"], in.Bars[0]["close"] = json.Number("112"), json.Number("88"), json.Number(closePrice)
			r, err = analyze(in)
			if err != nil || r["verdict_reason"] != "key_reversal" || r["confidence"] != "HIGH" || r["swing_levels"].(object)["stop_reference"] != stop {
				t.Fatal(r, err)
			}
		}
	}
}

func TestFailedBreakout(t *testing.T) {
	for _, delay := range []int{1, 2, 3, 4} {
		for _, dir := range []string{"CROWDED_LONG", "CROWDED_SHORT"} {
			in := weeks(55)
			in.Direction = dir
			for i := 1; i <= delay; i++ {
				level := 115
				if dir == "CROWDED_SHORT" {
					level = 85
				}
				in.Bars[i]["close"] = json.Number(fmt.Sprint(level))
				in.Bars[i]["high"] = json.Number("116")
				in.Bars[i]["low"] = json.Number("84")
			}
			r, err := analyze(in)
			if err != nil {
				t.Fatal(err)
			}
			failed := r["checks"].(object)["failed_breakout"].(object)
			if failed["triggered"] != (delay <= 3) {
				t.Fatal(delay, r)
			}
		}
	}
}
func TestPivotWindowAndGap(t *testing.T) {
	in := weeks(60)
	in.Bars[52]["high"] = json.Number("180")
	r, err := analyze(in)
	if err != nil || r["swing_levels"].(object)["stop_reference"] != 110.0 {
		t.Fatal(r, err)
	}
	in.Bars[51]["high"] = json.Number("200")
	r, err = analyze(in)
	if err != nil || r["swing_levels"].(object)["stop_reference"] != 200.0 {
		t.Fatal(r, err)
	}
	in.Bars = append(in.Bars[:1], in.Bars[2:]...)
	r, err = analyze(in)
	if err != nil || r["verdict_reason"] != "incomplete_weekly_history" {
		t.Fatal(r, err)
	}
}
