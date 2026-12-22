package main

import (
	"fmt"
	"math"
	"strconv"

	"github.com/atam84/okx-mcp/sdk/go"
)

const (
	up   = "up"
	down = "down"
	both = "both"
)

// params are the watch entry's parameters. The defaults are the rules of
// okx-trading's strategy F.
type params struct {
	// WindowH is the support and resistance window in hours: 24 (default) to
	// 168 on hourly candles, or 1 to 12 on 5-minute ones.
	WindowH *int `json:"window_h,omitempty"`
	// TargetPct is the take profit in percent of the entry, 2 by default;
	// Target gives it in price units instead.
	TargetPct *float64 `json:"target_pct,omitempty"`
	Target    *float64 `json:"target,omitempty"`
	// EntryZonePct is the outer part of the range where the entry rests.
	EntryZonePct *float64 `json:"entry_zone_pct,omitempty"`
	TrendDays    *int     `json:"trend_days,omitempty"`
	// StopBufferPct is the stop's distance beyond the weekly level.
	StopBufferPct *float64 `json:"stop_buffer_pct,omitempty"`
	// ModeBandPct is how far the price must cross the average to change the
	// mode.
	ModeBandPct *float64 `json:"mode_band_pct,omitempty"`
	// RepricePct and RepriceMinH say when a resting entry must move.
	RepricePct  *float64 `json:"reprice_pct,omitempty"`
	RepriceMinH *float64 `json:"reprice_min_h,omitempty"`
	// Direction keeps the entries of one mode only: both (default), up, down.
	Direction string `json:"direction,omitempty"`
	// Trade follows an order or a position that already exists.
	Trade *trade `json:"trade,omitempty"`
}

type trade struct {
	Mode       string  `json:"mode"`
	Status     string  `json:"status"`
	Entry      float64 `json:"entry"`
	TakeProfit float64 `json:"take_profit,omitempty"`
	Stop       float64 `json:"stop,omitempty"`
}

type config struct {
	window, trend                                     int
	targetPct, target, zone, buffer, band, drift, age float64
	direction                                         string
	trade                                             *trade
}

func normalize(p params) (config, error) {
	c := config{window: 24, trend: 7, targetPct: 2, zone: 25, buffer: 3, band: 0.3, drift: 0.3, age: 1, direction: both, trade: p.Trade}
	if p.WindowH != nil {
		c.window = *p.WindowH
	}
	if p.TrendDays != nil {
		c.trend = *p.TrendDays
	}
	if p.Direction != "" {
		c.direction = p.Direction
	}
	if p.Target != nil {
		if p.TargetPct != nil {
			return c, plugin.Invalid("conflicts_with_target_pct", "watch.params.target")
		}
		c.target, c.targetPct = *p.Target, 0
	}
	for _, f := range []struct {
		from   *float64
		to     *float64
		lo, hi float64
		name   string
	}{{p.TargetPct, &c.targetPct, 0.1, 50, "target_pct"}, {p.EntryZonePct, &c.zone, 1, 50, "entry_zone_pct"}, {p.StopBufferPct, &c.buffer, 0, 50, "stop_buffer_pct"},
		{p.ModeBandPct, &c.band, 0, 10, "mode_band_pct"}, {p.RepricePct, &c.drift, 0.05, 20, "reprice_pct"}, {p.RepriceMinH, &c.age, 0, 168, "reprice_min_h"}} {
		if f.from == nil {
			continue
		}
		if !(*f.from >= f.lo && *f.from <= f.hi) {
			return c, plugin.Invalid("out_of_range", "watch.params.%s", f.name)
		}
		*f.to = *f.from
	}
	switch {
	case c.window < 1 || c.window > 12 && c.window < 24 || c.window > 168:
		return c, plugin.Invalid("use_1_to_12_or_24_to_168", "watch.params.window_h")
	case c.trend < 1 || c.trend > 10:
		return c, plugin.Invalid("out_of_range", "watch.params.trend_days")
	case c.direction != both && c.direction != up && c.direction != down:
		return c, plugin.Invalid("use_both_up_or_down", "watch.params.direction")
	case p.Target != nil && !(c.target > 0):
		return c, plugin.Invalid("must_be_positive", "watch.params.target")
	}
	if t := c.trade; t != nil {
		side := 1.0
		if t.Mode == down {
			side = -1
		}
		switch {
		case t.Mode != up && t.Mode != down:
			return c, plugin.Invalid("use_up_or_down", "watch.params.trade.mode")
		case t.Status != pending && t.Status != open:
			return c, plugin.Invalid("use_pending_or_open", "watch.params.trade.status")
		case !(t.Entry > 0):
			return c, plugin.Invalid("must_be_positive", "watch.params.trade.entry")
		case t.TakeProfit < 0 || t.TakeProfit > 0 && side*(t.TakeProfit-t.Entry) <= 0:
			return c, plugin.Invalid("wrong_side_of_entry", "watch.params.trade.take_profit")
		case t.Stop < 0 || t.Stop > 0 && side*(t.Stop-t.Entry) >= 0:
			return c, plugin.Invalid("wrong_side_of_entry", "watch.params.trade.stop")
		}
	}
	return c, nil
}

// key identifies the configuration: another one restarts the cycle.
func (c config) key() string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	s := fmt.Sprintf("window_h=%d target_pct=%s target=%s entry_zone_pct=%s trend_days=%d stop_buffer_pct=%s mode_band_pct=%s reprice_pct=%s reprice_min_h=%s direction=%s",
		c.window, f(c.targetPct), f(c.target), f(c.zone), c.trend, f(c.buffer), f(c.band), f(c.drift), f(c.age), c.direction)
	if t := c.trade; t != nil {
		s += fmt.Sprintf(" trade=%s/%s/%s/%s/%s", t.Mode, t.Status, f(t.Entry), f(t.TakeProfit), f(t.Stop))
	}
	return s
}

// levels are strategy F's levels at a pass, as watch.py's sr_levels.
type levels struct {
	Price      float64 `json:"price"`
	Average    float64 `json:"average"`
	Mode       string  `json:"mode"`
	Support    float64 `json:"support"`
	Resistance float64 `json:"resistance"`
	WeekLow    float64 `json:"week_support"`
	WeekHigh   float64 `json:"week_resistance"`
	EntryUp    float64 `json:"entry_up"`
	EntryDown  float64 `json:"entry_down"`
}

func rangeOf(list []plugin.Bar) (lo, hi float64) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, b := range list {
		lo, hi = min(lo, b.Low), max(hi, b.High)
	}
	return lo, hi
}

// compute reads the mode from the price against the mean of the last closed
// hours, the window's range and the week's. mode is the previous one: it
// holds until the price crosses the average by the band.
func compute(w plugin.Watch, c config, mode string) (levels, error) {
	week := 24 * c.trend
	if len(w.H1) < week+1 {
		return levels{}, plugin.Invalid("not_enough_history", "watch.h1")
	}
	l := levels{Price: w.LastPrice}
	closed := w.H1[:len(w.H1)-1]
	for _, b := range closed[len(closed)-week:] {
		l.Average += b.Close
	}
	l.Average /= float64(week)
	if c.window >= 24 {
		if len(w.H1) < c.window {
			return levels{}, plugin.Invalid("not_enough_history", "watch.h1")
		}
		l.Support, l.Resistance = rangeOf(w.H1[len(w.H1)-c.window:])
	} else {
		if len(w.M5) < c.window*12 {
			return levels{}, plugin.Invalid("not_enough_history", "watch.m5")
		}
		l.Support, l.Resistance = rangeOf(w.M5[len(w.M5)-c.window*12:])
	}
	l.WeekLow, l.WeekHigh = rangeOf(w.H1[len(w.H1)-week:])
	zone := c.zone / 100 * (l.Resistance - l.Support)
	l.EntryUp, l.EntryDown = l.Support+zone, l.Resistance-zone
	l.Mode = down
	if l.Price > l.Average {
		l.Mode = up
	}
	switch {
	case mode == up && l.Price >= l.Average*(1-c.band/100):
		l.Mode = up
	case mode == down && l.Price <= l.Average*(1+c.band/100):
		l.Mode = down
	}
	return l, nil
}

func (l levels) entry(mode string) float64 {
	if mode == up {
		return l.EntryUp
	}
	return l.EntryDown
}

// exits are the take profit and the stop of a trade entered at price.
func (c config) exits(mode string, price, weekLow, weekHigh float64) (tp, stop float64) {
	target := c.target
	if target == 0 {
		target = price * c.targetPct / 100
	}
	if mode == up {
		return price + target, min(weekLow, price) * (1 - c.buffer/100)
	}
	return price - target, max(weekHigh, price) * (1 + c.buffer/100)
}
