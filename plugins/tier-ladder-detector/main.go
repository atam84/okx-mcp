// Command tier-ladder-detector is a watch detector (PL-05). It follows a
// virtual tier ladder on one pair, as okx-trading's tier_grid.py trades
// it, and reports when a tier would be sold or bought back and when the
// reference trails the price down. It places no order.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/atam84/okx-mcp/sdk/go"
)

const (
	id      = "tier-ladder-detector"
	version = 1
	stepMS  = 5 * 60 * 1000
)

// params are the watch entry's parameters.
type params struct {
	// StepPct is the distance between tiers, 2 by default.
	StepPct *float64 `json:"step_pct,omitempty"`
	// Tiers is the number of tiers, 4 by default.
	Tiers *int `json:"tiers,omitempty"`
	// HeldTiers are the tiers held in coins at the start, all by default;
	// the others wait in USDT one step below each other.
	HeldTiers *int `json:"held_tiers,omitempty"`
	// Ref is the starting reference, the last price by default.
	Ref *float64 `json:"ref,omitempty"`
	// StopPct buys a sold tier back at market when the price rises this far
	// above its sale; 0, the default, never does.
	StopPct *float64 `json:"stop_pct,omitempty"`
}

type config struct {
	step, ref, stop float64
	tiers, held     int
}

func (c config) key() string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	return fmt.Sprintf("step_pct=%s tiers=%d held_tiers=%d ref=%s stop_pct=%s", f(c.step*100), c.tiers, c.held, f(c.ref), f(c.stop*100))
}

func normalize(p params) (config, error) {
	c := config{step: 0.02, tiers: 4}
	if p.StepPct != nil {
		c.step = *p.StepPct / 100
	}
	if p.Tiers != nil {
		c.tiers = *p.Tiers
	}
	c.held = c.tiers
	if p.HeldTiers != nil {
		c.held = *p.HeldTiers
	}
	if p.Ref != nil {
		c.ref = *p.Ref
	}
	if p.StopPct != nil {
		c.stop = *p.StopPct / 100
	}
	switch {
	case !(c.step >= 0.002 && c.step <= 0.5):
		return c, plugin.Invalid("out_of_range", "watch.params.step_pct")
	case c.tiers < 1 || c.tiers > 20:
		return c, plugin.Invalid("out_of_range", "watch.params.tiers")
	case c.held < 0 || c.held > c.tiers:
		return c, plugin.Invalid("exceeds_tiers", "watch.params.held_tiers")
	case c.ref < 0 || math.IsInf(c.ref, 0) || math.IsNaN(c.ref):
		return c, plugin.Invalid("out_of_range", "watch.params.ref")
	case !(c.stop >= 0 && c.stop <= 1):
		return c, plugin.Invalid("out_of_range", "watch.params.stop_pct")
	}
	return c, nil
}

// tier is a sold tier, or a starting USDT tier (Sell 0), waiting to be
// bought back at Back.
type tier struct {
	Sell float64 `json:"sell,omitempty"`
	Back float64 `json:"back"`
}

// state is the ladder between passes.
type state struct {
	V       int     `json:"v"`
	Config  string  `json:"config"`
	Ref     float64 `json:"ref"`
	Held    int     `json:"held"`
	Waiting []tier  `json:"waiting"`
	// LastMS is the open time of the last 5-minute candle read.
	LastMS int64 `json:"last_ms"`
	Seq    int   `json:"seq"`
}

func price(v float64) string { return strconv.FormatFloat(v, 'g', 8, 64) }

func prices(list []float64) string {
	out := make([]string, len(list))
	for i, v := range list {
		out[i] = price(v)
	}
	return strings.Join(out, ", ")
}

// view is the ladder after the pass, in every event's data.
func (s *state) view(c config) map[string]any {
	v := map[string]any{"ref": s.Ref, "held": s.Held, "waiting": len(s.Waiting), "tiers": c.tiers, "step_pct": c.step * 100}
	if s.Held > 0 {
		v["next_sell"] = s.Ref * (1 + c.step)
	}
	if b, ok := s.nextBack(); ok {
		v["next_buyback"] = b
	}
	return v
}

// nextBack is the highest waiting buy-back, the first a fall reaches.
func (s *state) nextBack() (float64, bool) {
	best, ok := 0.0, false
	for _, w := range s.Waiting {
		if !ok || w.Back > best {
			best, ok = w.Back, true
		}
	}
	return best, ok
}

func (s *state) summary(c config) string {
	out := fmt.Sprintf("%d of %d tiers held, ref %s", s.Held, c.tiers, price(s.Ref))
	if s.Held > 0 {
		out += ", next sale " + price(s.Ref*(1+c.step))
	}
	if b, ok := s.nextBack(); ok {
		out += ", next buy-back " + price(b)
	}
	return out
}

func detect(w plugin.Watch, p params) (plugin.DetectorOutput, error) {
	var out plugin.DetectorOutput
	c, err := normalize(p)
	if err != nil {
		return out, err
	}
	closed := w.M5
	if len(closed) > 0 {
		closed = closed[:len(closed)-1] // the last candle is in progress
	}
	for i, b := range closed {
		if !(b.Open > 0 && b.High > 0 && b.Low > 0 && b.Close > 0) || b.Low > b.High {
			return out, plugin.Invalid("invalid_candle", "watch.m5[%d]", i)
		}
	}
	event := func(s *state, kind, severity, msg string, extra map[string]any) {
		s.Seq++
		data := s.view(c)
		for k, v := range extra {
			data[k] = v
		}
		raw, _ := json.Marshal(data)
		out.Events = append(out.Events, plugin.DetectorEvent{Kind: kind, Severity: severity, Message: msg, Key: kind + ":" + strconv.Itoa(s.Seq), Data: raw})
	}
	var s state
	known := len(w.State) > 0 && string(w.State) != "null" && json.Unmarshal(w.State, &s) == nil && s.V == version && s.Ref > 0
	if !known || s.Config != c.key() {
		start := c.ref
		if start == 0 {
			start = w.LastPrice
		}
		if start <= 0 && len(closed) > 0 {
			start = closed[len(closed)-1].Close
		}
		if start <= 0 {
			return out, errors.New("no price to start the ladder")
		}
		seq := s.Seq
		s = state{V: version, Config: c.key(), Ref: start, Held: c.held, Waiting: []tier{}, Seq: seq}
		for k := 1; k <= c.tiers-c.held; k++ {
			s.Waiting = append(s.Waiting, tier{Back: start * math.Pow(1-c.step, float64(k))})
		}
		if len(closed) > 0 {
			s.LastMS = closed[len(closed)-1].OpenMS
		}
		verb := "started"
		if known {
			verb = "restarted with new parameters"
		}
		event(&s, "ladder-start", plugin.Info, fmt.Sprintf("tier ladder %s on %s: %s", verb, w.Instrument, s.summary(c)), nil)
		return out, save(&out, s)
	}

	var sold, bought, stopped []float64
	trailed, read := false, 0
	gap := int64(0)
	for _, b := range closed {
		if b.OpenMS <= s.LastMS {
			continue
		}
		if read == 0 && s.LastMS > 0 && b.OpenMS > s.LastMS+stepMS {
			gap = b.OpenMS - s.LastMS - stepMS
		}
		read++
		path := [4]float64{b.Open, b.High, b.Low, b.Close}
		if b.Close >= b.Open {
			path = [4]float64{b.Open, b.Low, b.High, b.Close}
		}
		for _, px := range path {
			rest := s.Waiting[:0:0]
			for _, t := range s.Waiting {
				switch {
				case px <= t.Back:
					s.Held++
					s.Ref = t.Back
					bought = append(bought, t.Back)
				case c.stop > 0 && t.Sell > 0 && px >= t.Sell*(1+c.stop):
					s.Held++
					s.Ref = px
					stopped = append(stopped, px)
				default:
					rest = append(rest, t)
				}
			}
			s.Waiting = rest
			for s.Held > 0 && px >= s.Ref*(1+c.step) {
				sell := s.Ref * (1 + c.step)
				s.Held--
				s.Waiting = append(s.Waiting, tier{Sell: sell, Back: sell * (1 - c.step)})
				s.Ref = sell
				sold = append(sold, sell)
			}
			if len(s.Waiting) == 0 && px <= s.Ref*(1-c.step) {
				s.Ref, trailed = px, true
			}
		}
		s.LastMS = b.OpenMS
	}
	if gap > 0 {
		event(&s, "ladder-gap", plugin.Info, fmt.Sprintf("%d minutes of %s candles were not read: touches in that time are missing", gap/60000, w.Instrument),
			map[string]any{"missing_minutes": gap / 60000})
	}
	tiers := func(n int) string {
		if n == 1 {
			return "1 tier"
		}
		return strconv.Itoa(n) + " tiers"
	}
	if len(sold) > 0 {
		event(&s, "tier-sell", plugin.Action, fmt.Sprintf("%s: sell %s at %s; %s", w.Instrument, tiers(len(sold)), prices(sold), s.summary(c)), map[string]any{"levels": sold})
	}
	if len(bought) > 0 {
		event(&s, "tier-buyback", plugin.Action, fmt.Sprintf("%s: buy back %s at %s; %s", w.Instrument, tiers(len(bought)), prices(bought), s.summary(c)), map[string]any{"levels": bought})
	}
	if len(stopped) > 0 {
		event(&s, "tier-stop", plugin.Action, fmt.Sprintf("%s: rally stop, buy back %s at market near %s; %s", w.Instrument, tiers(len(stopped)), prices(stopped), s.summary(c)), map[string]any{"levels": stopped})
	}
	if trailed && len(sold)+len(bought)+len(stopped) == 0 {
		event(&s, "ref-trail", plugin.Info, fmt.Sprintf("%s: reference trailed down; %s", w.Instrument, s.summary(c)), nil)
	}
	return out, save(&out, s)
}

func save(out *plugin.DetectorOutput, s state) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	msg := json.RawMessage(raw)
	out.State = &msg
	return nil
}

func main() { plugin.MainDetector(id, detect) }
