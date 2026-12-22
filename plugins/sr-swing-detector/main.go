// Command sr-swing-detector is a watch detector (PL-05). It follows the
// cycle of okx-trading's strategy F on one pair, a swing between support
// and resistance on the side of the 7-day trend, and reports the entry to
// place, when it must move, and when the entry, the take profit or the stop
// is touched. It places no order.
package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/atam84/okx-mcp/sdk/go"
)

const (
	id      = "sr-swing-detector"
	version = 1
	stepMS  = 5 * 60 * 1000

	idle    = "idle"
	pending = "pending"
	open    = "open"
)

// state is the cycle between passes.
type state struct {
	V      int    `json:"v"`
	Config string `json:"config"`
	// Trend is the mode of the last pass, for the band.
	Trend  string `json:"trend"`
	Status string `json:"status"`
	// Mode, Entry, TP and Stop describe the resting entry or the open trade.
	Mode  string  `json:"mode"`
	Entry float64 `json:"entry"`
	TP    float64 `json:"take_profit"`
	Stop  float64 `json:"stop"`
	// PricedMS is when the entry was last placed or moved.
	PricedMS int64 `json:"priced_ms"`
	// Last is the price before the next candle to read.
	Last   float64 `json:"last"`
	LastMS int64   `json:"last_ms"`
	Seq    int     `json:"seq"`
}

func price(v float64) string { return strconv.FormatFloat(v, 'g', 6, 64) }

func verb(mode string) string {
	if mode == up {
		return "buy"
	}
	return "sell"
}

// context sums up the hourly indicators in a few words.
func context(w plugin.Watch) string {
	set, ok := w.Indicators["1h"]
	if !ok {
		return ""
	}
	side := "above"
	if set.Current.MACDHistogram < 0 {
		side = "under"
	}
	out := fmt.Sprintf("; 1h: RSI %.0f, MACD %s its signal", set.Current.RSI14, side)
	if v := set.Closed.VolumeRatio20; v != nil {
		out += fmt.Sprintf(", volume %.1fx", *v)
	}
	return out
}

type run struct {
	w   plugin.Watch
	c   config
	s   state
	l   levels
	out plugin.DetectorOutput
}

func (r *run) event(kind, severity, msg string, extra map[string]any) {
	r.s.Seq++
	data := map[string]any{"levels": r.l, "status": r.s.Status}
	if r.s.Status != idle {
		data["trade"] = map[string]any{"mode": r.s.Mode, "entry": r.s.Entry, "take_profit": r.s.TP, "stop": r.s.Stop}
	}
	if len(r.w.Indicators) > 0 {
		data["indicators"] = r.w.Indicators
	}
	for k, v := range extra {
		data[k] = v
	}
	raw, _ := json.Marshal(data)
	r.out.Events = append(r.out.Events, plugin.DetectorEvent{Kind: kind, Severity: severity, Message: r.w.Instrument + ": " + msg, Key: kind + ":" + strconv.Itoa(r.s.Seq), Data: raw})
}

// step moves the trade through one price; prev is the price before it.
func (r *run) step(px, prev float64) {
	s := &r.s
	side := 1.0
	if s.Mode == down {
		side = -1
	}
	switch s.Status {
	case pending:
		if side*(px-s.Entry) > 0 {
			return
		}
		// A price already past the entry when it was placed fills there.
		if side*(prev-s.Entry) <= 0 && side*(px-s.Entry) < 0 && prev > 0 {
			if r.c.trade == nil {
				s.Entry = px
				s.TP, s.Stop = r.c.exits(s.Mode, px, r.l.WeekLow, r.l.WeekHigh)
			}
		}
		s.Status = open
		r.event("swing-entry", plugin.Action, fmt.Sprintf("%s entry (%s) at %s touched: confirm the fill, then place the take profit %s and the stop %s%s",
			strings.ToUpper(s.Mode), verb(s.Mode), price(s.Entry), price(s.TP), price(s.Stop), context(r.w)), nil)
	case open:
		kind, at, text := "", 0.0, ""
		if side*(px-s.TP) >= 0 {
			kind, at, text = "swing-exit", s.TP, "take profit"
		} else if side*(px-s.Stop) <= 0 {
			kind, at, text = "swing-stop", s.Stop, "stop"
		} else {
			return
		}
		pct := side * (at/s.Entry - 1) * 100
		s.Status = idle
		r.event(kind, plugin.Action, fmt.Sprintf("%s trade from %s, %s %s touched: confirm it (%+.2f%% before fees)", strings.ToUpper(s.Mode), price(s.Entry), text, price(at), pct),
			map[string]any{"result_pct": pct, "exit": at, "trade": map[string]any{"mode": s.Mode, "entry": s.Entry, "take_profit": s.TP, "stop": s.Stop}})
	}
}

// place rests the entry of the current mode, or stands aside when the
// direction excludes it.
func (r *run) place(kind, why string) {
	s, mode := &r.s, r.l.Mode
	if r.c.direction != both && r.c.direction != mode {
		if s.Status == idle && s.Mode == "" {
			return
		}
		old := s.Status
		s.Status, s.Mode = idle, ""
		text := fmt.Sprintf("the trend is %s and only %s entries are followed: no entry", strings.ToUpper(mode), strings.ToUpper(r.c.direction))
		if old == pending {
			r.event("swing-reprice", plugin.Action, text+", cancel the resting one", nil)
		} else {
			r.event("swing-idle", plugin.Info, text, nil)
		}
		return
	}
	s.Status, s.Mode, s.Entry, s.PricedMS = pending, mode, r.l.entry(mode), r.w.NowMS
	s.TP, s.Stop = r.c.exits(mode, s.Entry, r.l.WeekLow, r.l.WeekHigh)
	bound := "support " + price(r.l.Support)
	if mode == down {
		bound = "resistance " + price(r.l.Resistance)
	}
	r.event(kind, plugin.Action, fmt.Sprintf("%s%s entry, %s at %s (%dh %s, price %s, %d-day average %s), take profit %s, stop %s%s", why, strings.ToUpper(mode), verb(mode), price(s.Entry),
		r.c.window, bound, price(r.l.Price), r.c.trend, price(r.l.Average), price(s.TP), price(s.Stop), context(r.w)), nil)
}

func detect(w plugin.Watch, p params) (plugin.DetectorOutput, error) {
	c, err := normalize(p)
	if err != nil {
		return plugin.DetectorOutput{}, err
	}
	for name, list := range map[string][]plugin.Bar{"m5": w.M5, "h1": w.H1} {
		for i, b := range list {
			if !(b.Open > 0 && b.High > 0 && b.Low > 0 && b.Close > 0) || b.Low > b.High {
				return plugin.DetectorOutput{}, plugin.Invalid("invalid_candle", "watch.%s[%d]", name, i)
			}
		}
	}
	if !(w.LastPrice > 0) || len(w.M5) < 2 {
		return plugin.DetectorOutput{}, plugin.Invalid("not_enough_history", "watch.m5")
	}
	r := &run{w: w, c: c}
	closed := w.M5[:len(w.M5)-1] // the last candle is in progress
	known := len(w.State) > 0 && string(w.State) != "null" && json.Unmarshal(w.State, &r.s) == nil && r.s.V == version && r.s.LastMS > 0
	if !known || r.s.Config != c.key() {
		r.s = state{V: version, Config: c.key(), Status: idle, Seq: r.s.Seq, LastMS: closed[len(closed)-1].OpenMS}
		if r.l, err = compute(w, c, ""); err != nil {
			return plugin.DetectorOutput{}, err
		}
		if t := c.trade; t != nil {
			r.s.Status, r.s.Mode, r.s.Entry, r.s.PricedMS = t.Status, t.Mode, t.Entry, w.NowMS
			r.s.TP, r.s.Stop = c.exits(t.Mode, t.Entry, r.l.WeekLow, r.l.WeekHigh)
			if t.TakeProfit > 0 {
				r.s.TP = t.TakeProfit
			}
			if t.Stop > 0 {
				r.s.Stop = t.Stop
			}
			r.event("swing-start", plugin.Info, fmt.Sprintf("following the %s %s trade at %s, take profit %s, stop %s; the trend is %s%s", t.Status, strings.ToUpper(t.Mode), price(t.Entry),
				price(r.s.TP), price(r.s.Stop), strings.ToUpper(r.l.Mode), context(w)), nil)
		} else {
			// Say once why no entry rests, when the direction excludes it.
			r.s.Mode = r.l.Mode
			r.place("swing-entry-due", "place the ")
		}
		r.s.Trend, r.s.Last = r.l.Mode, w.LastPrice
		return r.finish()
	}
	if r.l, err = compute(w, c, r.s.Trend); err != nil {
		return plugin.DetectorOutput{}, err
	}
	read, gap := 0, int64(0)
	for _, b := range closed {
		if b.OpenMS <= r.s.LastMS {
			continue
		}
		if read == 0 && b.OpenMS > r.s.LastMS+stepMS {
			gap = b.OpenMS - r.s.LastMS - stepMS
		}
		read++
		path := [4]float64{b.Open, b.High, b.Low, b.Close}
		if b.Close >= b.Open {
			path = [4]float64{b.Open, b.Low, b.High, b.Close}
		}
		for _, px := range path {
			r.step(px, r.s.Last)
			r.s.Last = px
		}
		r.s.LastMS = b.OpenMS
	}
	if gap > 0 {
		r.event("swing-gap", plugin.Info, fmt.Sprintf("%d minutes of candles were not read: touches in that time are missing", gap/60000), map[string]any{"missing_minutes": gap / 60000})
	}
	flipped := r.l.Mode != r.s.Trend
	r.s.Trend = r.l.Mode
	switch r.s.Status {
	case idle:
		r.place("swing-entry-due", "place the ")
	case pending:
		drift := (r.l.entry(r.s.Mode)/r.s.Entry - 1) * 100
		if float64(w.NowMS-r.s.PricedMS) < c.age*3600000 {
			break
		}
		if r.s.Mode != r.l.Mode {
			r.place("swing-reprice", "the trend turned "+strings.ToUpper(r.l.Mode)+": replace the resting entry by the ")
		} else if drift > c.drift || drift < -c.drift {
			r.place("swing-reprice", fmt.Sprintf("the level moved %+.2f%%: move the ", drift))
		}
	case open:
		if flipped {
			r.event("swing-mode", plugin.Info, fmt.Sprintf("the trend turned %s; the open %s trade keeps its take profit %s and its stop %s", strings.ToUpper(r.l.Mode), strings.ToUpper(r.s.Mode), price(r.s.TP), price(r.s.Stop)), nil)
		}
	}
	return r.finish()
}

func (r *run) finish() (plugin.DetectorOutput, error) {
	raw, err := json.Marshal(r.s)
	if err != nil {
		return plugin.DetectorOutput{}, err
	}
	msg := json.RawMessage(raw)
	r.out.State = &msg
	return r.out, nil
}

func main() { plugin.MainDetector(id, detect) }
