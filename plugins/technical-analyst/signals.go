package main

import (
	"fmt"
	"strconv"
)

// Long crowds test highs, short crowds test lows. All crossings are strict.
type direction bool

func (long direction) beyond(x, y float64) bool {
	if long {
		return x > y
	}
	return x < y
}
func (long direction) extreme(b bar) float64 {
	if long {
		return b.high
	}
	return b.low
}
func (long direction) prior(bars []bar, i, window int, closing bool) float64 {
	start := max(0, i-window)
	best := bars[start]
	for _, b := range bars[start+1 : i] {
		if closing && long.beyond(b.close, best.close) || !closing && long.beyond(long.extreme(b), long.extreme(best)) {
			best = b
		}
	}
	if closing {
		return best.close
	}
	return long.extreme(best)
}
func price(v float64) string {
	if v < 1e-4 || v >= 1e21 {
		return strconv.FormatFloat(v, 'e', -1, 64)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func (long direction) pivot(bars []bar) object {
	n := len(bars)
	for i := n - 3; i >= max(2, n-52); i-- {
		level := long.extreme(bars[i])
		valid := true
		for _, j := range []int{i - 2, i - 1, i + 1, i + 2} {
			if !long.beyond(level, long.extreme(bars[j])) {
				valid = false
				break
			}
		}
		if valid {
			return object{"price": level, "fallback": false, "week_of": bars[i].week}
		}
	}
	best := bars[n-13]
	for _, b := range bars[n-12:] {
		if long.beyond(long.extreme(b), long.extreme(best)) {
			best = b
		}
	}
	return object{"price": long.extreme(best), "fallback": true, "week_of": best.week}
}

func (long direction) reversal(bars []bar) (int, object) {
	side, opposite := "high", "low"
	if !long {
		side, opposite = opposite, side
	}
	for i := len(bars) - 1; i >= len(bars)-4; i-- {
		b := bars[i]
		level := long.extreme(b)
		if long.beyond(level, long.prior(bars, i, 13, false)) && (!long).beyond(b.close, (!long).extreme(bars[i-1])) {
			return i, object{"triggered": true, "week_of": b.week, "swing_window_weeks_used": 13, "extreme_window_weeks_used": min(i, 52),
				"is_full_window_extreme": long.beyond(level, long.prior(bars, i, 52, false)),
				"detail":                 fmt.Sprintf("week %s: new 13-week %s (%s) followed by a close through the prior week's %s", b.week, side, price(level), opposite)}
		}
	}
	return -1, object{"triggered": false, "week_of": nil, "swing_window_weeks_used": nil, "extreme_window_weeks_used": nil,
		"is_full_window_extreme": false, "detail": "no weekly key reversal within the signal-recency window"}
}

func (long direction) failedExtreme(bars []bar) (int, object) {
	for i := len(bars) - 1; i >= len(bars)-4; i-- {
		b := bars[i]
		level := long.prior(bars, i, 52, false)
		if long.beyond(long.extreme(b), level) && long.beyond(level, b.close) {
			return i, object{"triggered": true, "attempted_level": level, "week_of": b.week, "window_weeks_used": min(52, i),
				"detail": fmt.Sprintf("week %s: intraweek poke through %s (%d-week prior extreme), closed back through it", b.week, price(level), min(i, 52))}
		}
	}
	return -1, object{"triggered": false, "attempted_level": nil, "week_of": nil, "window_weeks_used": nil,
		"detail": "no failed extreme within the signal-recency window"}
}

func (long direction) failedBreakout(bars []bar) (int, object) {
	n := len(bars)
	latest := -1
	word := "above"
	if !long {
		word = "below"
	}
	result := object{"triggered": false, "breakout_level": nil, "week_of": nil, "window_weeks_used": nil,
		"detail": "no failed breakout within the signal-recency window"}
	// The failure must be recent, but the breakout may precede the four-week scan.
	for i := n - 7; i < n-1; i++ {
		level := long.prior(bars, i, 52, false)
		if !long.beyond(bars[i].close, level) {
			continue
		}
		for j := i + 1; j <= min(i+3, n-1); j++ {
			if !long.beyond(level, bars[j].close) {
				continue
			}
			if j >= n-4 && j > latest {
				latest = j
				result = object{"triggered": true, "breakout_level": level, "week_of": bars[j].week, "window_weeks_used": min(i, 52),
					"detail": fmt.Sprintf("closing breakout %s %s at week %s, failed (closed back through) at week %s", word, price(level), bars[i].week, bars[j].week)}
			}
			break // only the first failure of this breakout counts
		}
	}
	return latest, result
}

func evaluate(bars []bar, long direction, out object) {
	k, kr := long.reversal(bars)
	e, fe := long.failedExtreme(bars)
	b, fb := long.failedBreakout(bars)
	latest := max(k, e, b)
	cont := object{"new_closing_extreme_with_crowd": false, "week_of": nil, "window_weeks_used": nil}
	out["checks"] = object{"weekly_key_reversal": kr, "failed_extreme": fe, "failed_breakout": fb, "continuation": cont}
	high, low := direction(true).pivot(bars), direction(false).pivot(bars)
	ref := high["price"]
	if !long {
		ref = low["price"]
	}
	out["swing_levels"] = object{"nearest_swing_high": high, "nearest_swing_low": low, "stop_reference": ref}
	out["verdict"] = "NOT_CONFIRMED"
	for i := max(len(bars)-4, latest+1); i < len(bars); i++ {
		if long.beyond(bars[i].close, long.prior(bars, i, 52, true)) {
			cont["new_closing_extreme_with_crowd"] = true
			cont["week_of"] = bars[i].week
			cont["window_weeks_used"] = min(i, 52)
			out["verdict_reason"] = "continuation_intact"
			return
		}
	}
	if latest < 0 {
		out["verdict_reason"] = "no_reversal_evidence"
		return
	}
	out["verdict"] = "CONFIRMED"
	switch latest {
	case k:
		out["verdict_reason"] = "key_reversal"
	case e:
		out["verdict_reason"] = "failed_extreme"
	default:
		out["verdict_reason"] = "failed_breakout"
	}
	hits := 0
	for _, idx := range []int{k, e, b} {
		if idx >= 0 {
			hits++
		}
	}
	if hits >= 2 || k >= 52 && kr["is_full_window_extreme"] == true {
		out["confidence"] = "HIGH"
	}
}
