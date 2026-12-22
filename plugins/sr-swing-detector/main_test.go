package main

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/atam84/okx-mcp/sdk/go"
	"github.com/atam84/okx-mcp/sdk/go/plugintest"
)

const t0 = int64(1797940800000) // 2026-12-22T12:00:00Z

// pass builds a pass at minute m after t0. Every hour ranges from low to
// high and closes at average; candles are the 5-minute candles from t0 on.
func pass(state *json.RawMessage, p string, m int, last, low, high, average float64, candles ...[4]float64) plugin.Watch {
	w := plugin.Watch{Entry: "sol", Instrument: "SOL-USDT", Params: json.RawMessage(p), State: json.RawMessage("null"), LastPrice: last, NowMS: t0 + int64(m)*60000}
	if state != nil {
		w.State = *state
	}
	for i := 250; i >= 0; i-- {
		c := average
		if i == 0 {
			c = last
		}
		w.H1 = append(w.H1, plugin.Bar{OpenMS: t0 - int64(i)*3600000, Open: average, High: high, Low: low, Close: c})
	}
	for i := 199 - len(candles); i > 0; i-- {
		w.M5 = append(w.M5, plugin.Bar{OpenMS: t0 - int64(i)*stepMS, Open: average, High: average, Low: average, Close: average})
	}
	for i, c := range candles {
		w.M5 = append(w.M5, plugin.Bar{OpenMS: t0 + int64(i)*stepMS, Open: c[0], High: c[1], Low: c[2], Close: c[3]})
	}
	w.M5 = append(w.M5, plugin.Bar{OpenMS: t0 + int64(len(candles))*stepMS, Open: last, High: last, Low: last, Close: last})
	return w
}

func detectOK(t *testing.T, w plugin.Watch, want string) plugin.DetectorOutput {
	t.Helper()
	out, err := plugintest.RunDetector(t, id, detect, w)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range out.Events {
		kinds = append(kinds, e.Kind+"/"+e.Severity)
		if len([]rune(e.Message)) > 300 || len(e.Data) > 4096 {
			t.Errorf("event too large: %s", e.Message)
		}
	}
	if got := strings.Join(kinds, " "); got != want {
		t.Fatalf("events %q, want %q", got, want)
	}
	return out
}

func stateOf(t *testing.T, out plugin.DetectorOutput) state {
	t.Helper()
	var s state
	if err := json.Unmarshal(*out.State, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// An uptrend trade: entry at the quarter of the 90-110 range, 2% target,
// stop 3% under the weekly support, then the next entry.
func TestUpTrade(t *testing.T) {
	out := detectOK(t, pass(nil, `{}`, 0, 101, 90, 110, 100), "swing-entry-due/action")
	if msg := out.Events[0].Message; msg != "SOL-USDT: place the UP entry, buy at 95 (24h support 90, price 101, 7-day average 100), take profit 96.9, stop 87.3" {
		t.Error(msg)
	}
	s := stateOf(t, out)
	if s.Status != pending || s.Mode != up || !near(s.Entry, 95) || !near(s.TP, 96.9) || !near(s.Stop, 87.3) {
		t.Fatalf("%+v", s)
	}
	// Nothing touched: silence, and candles are read once.
	out = detectOK(t, pass(out.State, `{}`, 6, 100.5, 90, 110, 100, [4]float64{101, 101, 99, 100.5}), "")
	// The entry is touched, then the take profit in the next candle.
	candles := [][4]float64{{101, 101, 99, 100.5}, {100, 100, 94, 95.5}, {95.5, 97, 95.2, 96.95}}
	out = detectOK(t, pass(out.State, `{}`, 16, 100.5, 90, 110, 100, candles...), "swing-entry/action swing-exit/action swing-entry-due/action")
	var data struct {
		Result float64 `json:"result_pct"`
	}
	if json.Unmarshal(out.Events[1].Data, &data) != nil || !near(data.Result, 2) {
		t.Errorf("%s", out.Events[1].Data)
	}
	if s = stateOf(t, out); s.Status != pending || s.Seq != 4 {
		t.Fatalf("%+v", s)
	}
}

// A downtrend trade that runs into its stop, and a mode flip meanwhile.
func TestDownStop(t *testing.T) {
	out := detectOK(t, pass(nil, `{"target":3}`, 0, 99, 90, 110, 100), "swing-entry-due/action")
	if s := stateOf(t, out); s.Mode != down || !near(s.Entry, 105) || !near(s.TP, 102) || !near(s.Stop, 113.3) {
		t.Fatalf("%+v", s)
	}
	out = detectOK(t, pass(out.State, `{"target":3}`, 6, 104, 90, 110, 100, [4]float64{99, 106, 99, 104}), "swing-entry/action swing-mode/info")
	out = detectOK(t, pass(out.State, `{"target":3}`, 11, 113, 90, 110, 100, [4]float64{99, 106, 99, 104}, [4]float64{104, 114, 104, 113}), "swing-stop/action swing-entry-due/action")
	if !strings.Contains(out.Events[0].Message, "DOWN trade from 105, stop 113.3 touched: confirm it (-7.90% before fees)") {
		t.Error(out.Events[0].Message)
	}
}

func TestRepriceAndBand(t *testing.T) {
	out := detectOK(t, pass(nil, `{}`, 0, 101, 90, 110, 100), "swing-entry-due/action")
	// The level moved, but less than an hour ago; then an hour passed.
	detectOK(t, pass(out.State, `{}`, 30, 101, 92, 110, 100), "")
	moved := detectOK(t, pass(out.State, `{}`, 60, 101, 92, 110, 100), "swing-reprice/action")
	if s := stateOf(t, moved); !near(s.Entry, 96.5) || !strings.Contains(moved.Events[0].Message, "the level moved +1.58%: move the UP entry, buy at 96.5") {
		t.Fatalf("%+v %s", s, moved.Events[0].Message)
	}
	detectOK(t, pass(out.State, `{}`, 60, 101, 90.1, 110, 100), "") // 0.08%: not worth moving
	// Inside the 0.3% band the mode holds; beyond it the entry changes side.
	detectOK(t, pass(out.State, `{}`, 60, 99.8, 90, 110, 100), "")
	flip := detectOK(t, pass(out.State, `{}`, 60, 99.6, 90, 110, 100), "swing-reprice/action")
	if s := stateOf(t, flip); s.Mode != down || !strings.Contains(flip.Events[0].Message, "the trend turned DOWN: replace the resting entry by the DOWN entry, sell at 105") {
		t.Fatalf("%+v %s", s, flip.Events[0].Message)
	}
}

func TestDirection(t *testing.T) {
	const p = `{"direction":"down"}`
	out := detectOK(t, pass(nil, p, 0, 101, 90, 110, 100), "swing-idle/info")
	out = detectOK(t, pass(out.State, p, 5, 101, 90, 110, 100), "")
	out = detectOK(t, pass(out.State, p, 10, 99, 90, 110, 100), "swing-entry-due/action")
	out = detectOK(t, pass(out.State, p, 80, 101, 90, 110, 100), "swing-reprice/action")
	if !strings.Contains(out.Events[0].Message, "cancel the resting one") || stateOf(t, out).Status != idle {
		t.Error(out.Events[0].Message)
	}
}

// An existing position is followed with its own exits.
func TestTrade(t *testing.T) {
	const p = `{"trade":{"mode":"up","status":"open","entry":100,"take_profit":104,"stop":95}}`
	out := detectOK(t, pass(nil, p, 0, 101, 90, 110, 100), "swing-start/info")
	out = detectOK(t, pass(out.State, p, 6, 104, 90, 110, 100, [4]float64{101, 104, 101, 104}), "swing-exit/action swing-entry-due/action")
	if !strings.Contains(out.Events[0].Message, "take profit 104 touched: confirm it (+4.00% before fees)") {
		t.Error(out.Events[0].Message)
	}
	// New parameters restart the cycle.
	detectOK(t, pass(out.State, `{}`, 10, 101, 90, 110, 100), "swing-entry-due/action")
}

func TestShortWindowGapAndIndicators(t *testing.T) {
	w := pass(nil, `{"window_h":1}`, 0, 101, 90, 110, 100)
	for i := range w.M5[188:] {
		w.M5[188+i].Low, w.M5[188+i].High = 98, 102
	}
	atr, volume := 1.0, 2.34
	w.Indicators = map[string]plugin.WatchIndicatorSet{"1h": {Closed: plugin.Indicators{RSI14: 40, ATR14: &atr, VolumeRatio20: &volume}, Current: plugin.Indicators{RSI14: 44.4, MACDHistogram: -1}},
		"5m": {Closed: plugin.Indicators{ATR14: &atr, SMA200: &atr, VolumeRatio20: &volume}}}
	out := detectOK(t, w, "swing-entry-due/action")
	if s := stateOf(t, out); !near(s.Entry, 99) || !strings.HasSuffix(out.Events[0].Message, "; 1h: RSI 44, MACD under its signal, volume 2.3x") || !strings.Contains(string(out.Events[0].Data), `"indicators":{"1h"`) {
		t.Fatalf("%+v %s", s, out.Events[0].Message)
	}
	late := pass(out.State, `{"window_h":1}`, 25*60, 101, 90, 110, 100)
	for i := range late.M5 {
		late.M5[i].OpenMS += 25 * 3600000
	}
	out, err := plugintest.RunDetector(t, id, detect, late)
	if err != nil || out.Events[0].Kind != "swing-gap" {
		t.Fatalf("%+v %v", out.Events, err)
	}
}

func TestRefusals(t *testing.T) {
	for p, rule := range map[string]string{`{"window_h":18}`: "use_1_to_12", `{"direction":"left"}`: "use_both", `{"target":1,"target_pct":2}`: "conflicts", `{"entry_zone_pct":80}`: "out_of_range",
		`{"trade":{"mode":"up","status":"open","entry":100,"stop":101}}`: "wrong_side", `{"trade":{"mode":"up","status":"done","entry":100}}`: "use_pending", `{"unknown":1}`: "analysis_failed"} {
		if _, err := plugintest.RunDetector(t, id, detect, pass(nil, p, 0, 101, 90, 110, 100)); err == nil || !strings.Contains(err.Error(), rule) {
			t.Errorf("%s: %v", p, err)
		}
	}
	short := pass(nil, `{}`, 0, 101, 90, 110, 100)
	short.H1 = short.H1[151:]
	if _, err := plugintest.RunDetector(t, id, detect, short); err == nil || !strings.Contains(err.Error(), "not_enough_history") {
		t.Error(err)
	}
}
