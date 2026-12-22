package main

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/atam84/okx-mcp/sdk/go"
	"okx-mcp/internal/daemon"
	"okx-mcp/internal/simulation"
	"okx-mcp/internal/watch"
)

// The tier-ladder-detector plugin, read an hour at a time by the core,
// reports the same trades as the PL-12 engine on the same candles.
func TestTierLadderDetectorMatchesBacktest(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OKX_PLUGINS_DIR", dir)
	t.Setenv("OKX_CONFIG_DIR", t.TempDir())
	buildPlugin(t, dir, "tier-ladder-detector")
	m, err := detectorPlugins("", "")
	if err != nil || m == nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	var bars []plugin.Bar
	var ladder []simulation.LadderBar
	prev := 10.0
	for i := range 1200 {
		c := 10 * (1 + 0.06*math.Sin(float64(i)/40) + 0.02*math.Sin(float64(i)/7))
		o := prev
		if i == 0 {
			o = c
		}
		h, l := max(o, c)*1.004, min(o, c)*0.996
		if i == 0 {
			h, l = c, c
		}
		bars = append(bars, plugin.Bar{OpenMS: start + int64(i)*300000, Open: o, High: h, Low: l, Close: c})
		ladder = append(ladder, simulation.LadderBar{OpenMS: start + int64(i)*300000, Open: o, High: h, Low: l, Close: c})
		prev = c
	}
	for _, tc := range []struct {
		params string
		cfg    simulation.LadderConfig
	}{
		{`{"step_pct":2,"tiers":4}`, simulation.LadderConfig{Tiers: 4, StepPct: 2}},
		{`{"step_pct":1.5,"tiers":6,"stop_pct":3}`, simulation.LadderConfig{Tiers: 6, StepPct: 1.5, StopPct: 3}},
		{`{"step_pct":3,"tiers":4,"held_tiers":2}`, simulation.LadderConfig{Tiers: 4, StepPct: 3, StartFrom: simulation.StartMixed, CoinPct: 50}},
	} {
		want, err := simulation.RunLadder(tc.cfg, ladder, 5*time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		state := json.RawMessage("null")
		count := map[string]int{}
		var waiting int
		for end := 1; ; end = min(end+12, len(bars)) {
			window := append([]plugin.Bar{}, bars[max(0, end-99):end]...)
			last := window[len(window)-1]
			window = append(window, plugin.Bar{OpenMS: last.OpenMS + 300000, Open: last.Close, High: last.Close, Low: last.Close, Close: last.Close})
			input, _ := json.Marshal(plugin.DetectorInput{Watch: plugin.Watch{Entry: "op", Instrument: "OP-USDT", Params: json.RawMessage(tc.params),
				State: state, LastPrice: last.Close, M5: window, H1: []plugin.Bar{}}})
			raw, err := m.Detect(context.Background(), "tier-ladder-detector", input)
			if err != nil {
				t.Fatal(err)
			}
			var out plugin.DetectorOutput
			if err := json.Unmarshal(raw, &out); err != nil || out.State == nil {
				t.Fatal(string(raw), err)
			}
			for _, e := range out.Events {
				var data struct{ Levels []float64 }
				_ = json.Unmarshal(e.Data, &data)
				count[e.Kind] += max(len(data.Levels), 1)
			}
			state = *out.State
			var s struct{ Waiting []json.RawMessage }
			_ = json.Unmarshal(state, &s)
			waiting = len(s.Waiting)
			if end == len(bars) {
				break
			}
		}
		// Every tier sold is bought back, stopped or still waiting. A buy-back
		// of a starting USDT tier is no round trip, and those not bought back
		// still wait.
		usdtTiers := 0
		if tc.cfg.StartFrom == simulation.StartMixed {
			usdtTiers = tc.cfg.Tiers - int(math.Round(float64(tc.cfg.Tiers)*tc.cfg.CoinPct/100))
		}
		usdtWaiting := usdtTiers - (count["tier-buyback"] - want.RoundTrips)
		if count["tier-stop"] != want.Stops || waiting != want.WaitingBuys || count["ladder-gap"] != 0 ||
			count["tier-sell"] != want.RoundTrips+want.Stops+waiting-usdtWaiting || usdtWaiting < 0 ||
			want.RoundTrips < 10 || tc.cfg.StopPct > 0 && want.Stops == 0 {
			t.Errorf("%s: detector %v waiting %d, backtest trips %d stops %d waiting %d", tc.params, count, waiting, want.RoundTrips, want.Stops, want.WaitingBuys)
		}
	}
}

// watch add checks a plugin detector and its parameters; watch once runs it.
func TestWatchPluginDetector(t *testing.T) {
	isolateStore(t)
	t.Setenv("OKX_API_KEY", "never-loaded")
	dir := t.TempDir()
	t.Setenv("OKX_PLUGINS_DIR", dir)
	t.Setenv("OKX_CONFIG_DIR", t.TempDir())
	publicFetcher = func(bool) (daemon.Market, error) { return steadyMarket(), nil }
	buildPlugin(t, dir, "tier-ladder-detector")
	buildPlugin(t, dir, "count-samples")
	for _, bad := range []struct{ args []string }{
		{[]string{"-detectors", "plugin:nope"}},
		{[]string{"-detectors", "plugin:count-samples"}},
		{[]string{"-detectors", "plugin:tier-ladder-detector", "-params", `{"tier-ladder-detector":{"step_pct":0.01}}`}},
		{[]string{"-detectors", "plugin:tier-ladder-detector", "-params", `{"tier-ladder-detector":{"steps":2}}`}},
		{[]string{"-detectors", "big-move", "-params", `{"tier-ladder-detector":{}}`}},
		{[]string{"-detectors", "plugin:tier-ladder-detector", "-params", `[1]`}},
	} {
		if code, out := cliOutput(t, append([]string{"watch", "add", "SOL-USDT"}, bad.args...)...); code == 0 {
			t.Errorf("accepted %v: %s", bad.args, out)
		} else if strings.Contains(strings.Join(bad.args, " "), "0.01") && !strings.Contains(out, "watch.params.step_pct (minimum)") {
			t.Errorf("message: %s", out)
		}
	}
	code, out := cliOutput(t, "watch", "add", "SOL-USDT", "-id", "sol-ladder", "-detectors", "plugin:tier-ladder-detector",
		"-params", `{"tier-ladder-detector":{"step_pct":2,"tiers":4,"ref":10}}`)
	if code != 0 || !strings.Contains(out, `"plugin:tier-ladder-detector"`) || !strings.Contains(out, `"plugin_params": {`) {
		t.Fatal(code, out)
	}
	code, out = cliOutput(t, "watch", "once")
	r := decode[watch.Report](t, out)
	if code != 0 || len(r.Events) != 1 || r.Events[0].Kind != "ladder-start" || r.Events[0].Detector != "plugin:tier-ladder-detector" || len(r.Errors) != 0 {
		t.Fatal(code, out)
	}
	// Ten minutes later, two candles from 9 to 11: the first trails the
	// reference to 9 and sells the four tiers on the way up, the second buys
	// three back on its dip and sells them again. Events group the pass by
	// kind; their ladder is the one after the pass.
	old := dataNow
	dataNow = func() time.Time { return old().Add(10 * time.Minute) }
	code, out = cliOutput(t, "watch", "once")
	r = decode[watch.Report](t, out)
	if code != 3 || len(r.Events) != 2 || r.Events[0].Kind != "tier-sell" || r.Events[1].Kind != "tier-buyback" || r.Actions != 2 ||
		!strings.Contains(r.Events[0].Message, "sell 7 tiers at 9.18, 9.3636, 9.550872, 9.7418894, 9.7379927, 9.9327525, 10.131408; 0 of 4 tiers held") ||
		!strings.Contains(r.Events[1].Message, "buy back 3 tiers at 9.176328, 9.3598546, 9.5470517;") {
		t.Fatal(code, out)
	}
	// Without the plugin directory the detector fails on its entry only.
	t.Setenv("OKX_PLUGINS_DIR", t.TempDir())
	if code, out := cliOutput(t, "watch", "add", "SOL-USDT", "-id", "x", "-detectors", "plugin:tier-ladder-detector"); code == 0 || !strings.Contains(out, "unknown plugin") {
		t.Fatal(code, out)
	}
}

// The sr-swing-detector plugin gets a week of hours and the indicators; the
// tier ladder plugin, which does not ask for them, still runs beside it.
func TestWatchSwingDetector(t *testing.T) {
	isolateStore(t)
	t.Setenv("OKX_API_KEY", "never-loaded")
	dir := t.TempDir()
	t.Setenv("OKX_PLUGINS_DIR", dir)
	t.Setenv("OKX_CONFIG_DIR", t.TempDir())
	publicFetcher = func(bool) (daemon.Market, error) { return steadyMarket(), nil }
	buildPlugin(t, dir, "sr-swing-detector")
	buildPlugin(t, dir, "tier-ladder-detector")
	if code, out := cliOutput(t, "plugins", "test", "sr-swing-detector"); code != 0 || !strings.Contains(out, `"swing-entry"`) || !strings.Contains(out, `"swing-exit"`) {
		t.Fatal(code, out)
	}
	code, out := cliOutput(t, "watch", "add", "SOL-USDT", "-detectors", "plugin:sr-swing-detector,plugin:tier-ladder-detector", "-params", `{"sr-swing-detector":{"target_pct":1.5}}`)
	if code != 0 {
		t.Fatal(out)
	}
	code, out = cliOutput(t, "watch", "once")
	r := decode[watch.Report](t, out)
	if code != 3 || len(r.Errors) != 0 || len(r.Events) != 2 || r.Events[0].Kind != "swing-entry-due" || r.Events[1].Kind != "ladder-start" ||
		!strings.Contains(r.Events[0].Message, "UP entry, buy at 38.1") || !strings.Contains(r.Events[0].Message, "1h: RSI") || !strings.Contains(string(r.Events[0].Data), `"sma_200"`) {
		t.Fatal(code, out)
	}
}
