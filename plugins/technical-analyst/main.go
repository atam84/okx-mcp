// Command technical-analyst checks completed weekly price action offline.
package main

import (
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/atam84/okx-mcp/sdk/go"
)

const id = "technical-analyst"

type object = map[string]any
type input struct {
	Bars      []object `json:"daily_bars"`
	Direction string   `json:"direction"`
	AsOf      string   `json:"as_of"`
}
type bar struct {
	week             string
	high, low, close float64
	last             time.Time
}

func monday(d time.Time) time.Time { return d.AddDate(0, 0, -(int(d.Weekday())+6)%7) }
func numeric(v any) (float64, bool) {
	raw, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := raw.Float64()
	return f, err == nil
}

func aggregate(rows []object, cutoff time.Time) ([]bar, error) {
	byWeek := map[string]*bar{}
	seen := map[string]bool{}
	for _, row := range rows {
		date, _ := row["date"].(string)
		at, err := time.Parse(time.DateOnly, date)
		if err != nil || at.Year() == 0 {
			return nil, errors.New("invalid date")
		}
		if !at.Before(cutoff) {
			continue
		}
		if seen[date] {
			return nil, errors.New("duplicate date")
		}
		seen[date] = true
		open, o := numeric(row["open"])
		high, h := numeric(row["high"])
		low, l := numeric(row["low"])
		closePrice, c := numeric(row["close"])
		if !o || !h || !l || !c || low <= 0 || open < low || open > high || closePrice < low || closePrice > high {
			return nil, errors.New("invalid OHLC")
		}
		if raw, has := row["volume"]; has {
			if volume, ok := numeric(raw); !ok || volume < 0 {
				return nil, errors.New("invalid volume")
			}
		}
		key := monday(at).Format(time.DateOnly)
		b := byWeek[key]
		if b == nil {
			byWeek[key] = &bar{key, high, low, closePrice, at}
			continue
		}
		b.high = max(high, b.high)
		b.low = min(low, b.low)
		if at.After(b.last) {
			b.last = at
			b.close = closePrice
		}
	}
	bars := make([]bar, 0, len(byWeek))
	for _, b := range byWeek {
		bars = append(bars, *b)
	}
	sort.Slice(bars, func(i, j int) bool { return bars[i].week < bars[j].week })
	return bars, nil
}

func analyze(in input) (object, error) {
	asOf, err := time.Parse(time.DateOnly, in.AsOf)
	if err != nil || asOf.Year() == 0 || in.Bars == nil || in.Direction != "CROWDED_LONG" && in.Direction != "CROWDED_SHORT" {
		return nil, errors.New("invalid inputs")
	}
	cutoff := monday(asOf)
	bars, err := aggregate(in.Bars, cutoff)
	if err != nil {
		return nil, err
	}
	n := len(bars)
	result := object{"checks": nil, "swing_levels": nil, "confidence": "MEDIUM", "weekly_bars_used": n,
		"last_completed_week": nil, "verdict": "INSUFFICIENT_DATA", "verdict_reason": "insufficient_weekly_bars"}
	if n > 0 {
		result["last_completed_week"] = bars[n-1].week
	}
	if n < 30 {
		return result, nil
	}
	if bars[0].week != cutoff.AddDate(0, 0, -7*n).Format(time.DateOnly) {
		result["verdict_reason"] = "incomplete_weekly_history"
		return result, nil
	}
	evaluate(bars, direction(in.Direction == "CROWDED_LONG"), result)
	return result, nil
}
func main() { plugin.Main(id, analyze) }
