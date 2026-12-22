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

func bar(i int, o, h, l, c float64) plugin.Bar {
	return plugin.Bar{OpenMS: t0 + int64(i)*stepMS, Open: o, High: h, Low: l, Close: c, VolumeUSDT: 1000}
}

func pass(state json.RawMessage, p string, last float64, bars ...plugin.Bar) plugin.Watch {
	in := bars[len(bars)-1]
	bars = append(bars, plugin.Bar{OpenMS: in.OpenMS + stepMS, Open: last, High: last, Low: last, Close: last})
	if state == nil {
		state = json.RawMessage("null")
	}
	return plugin.Watch{Entry: "op", Instrument: "OP-USDT", Params: json.RawMessage(p), State: state, LastPrice: last, M5: bars, H1: []plugin.Bar{}}
}

func kinds(out plugin.DetectorOutput) string {
	var k []string
	for _, e := range out.Events {
		k = append(k, e.Kind+"/"+e.Severity+"/"+e.Key)
	}
	return strings.Join(k, " ")
}

func TestLadder(t *testing.T) {
	// First pass: the ladder starts at the last price, every tier held.
	out, err := plugintest.RunDetector(t, id, detect, pass(nil, `{"step_pct":2,"tiers":4}`, 10, bar(0, 10, 10, 10, 10)))
	if err != nil || kinds(out) != "ladder-start/info/ladder-start:1" || out.State == nil {
		t.Fatalf("%+v %v", out, err)
	}
	if msg := out.Events[0].Message; msg != "tier ladder started on OP-USDT: 4 of 4 tiers held, ref 10, next sale 10.2" {
		t.Error(msg)
	}
	var s state
	if json.Unmarshal(*out.State, &s) != nil || s.Ref != 10 || s.Held != 4 || len(s.Waiting) != 0 || s.LastMS != t0 || s.Config != "step_pct=2 tiers=4 held_tiers=4 ref=0 stop_pct=0" {
		t.Fatalf("%+v", s)
	}
	// A rise sells a tier at 10.2; the next candle falls to its buy-back
	// at 9.996, as tier_grid.py orders the intra-candle path.
	out, err = plugintest.RunDetector(t, id, detect, pass(*out.State, `{"step_pct":2,"tiers":4}`, 10,
		bar(0, 10, 10, 10, 10), bar(1, 10, 10.25, 9.98, 10.22), bar(2, 10.22, 10.3, 9.99, 10)))
	if err != nil || kinds(out) != "tier-sell/action/tier-sell:2 tier-buyback/action/tier-buyback:3" {
		t.Fatalf("%+v %v", kinds(out), err)
	}
	if msg := out.Events[0].Message; msg != "OP-USDT: sell 1 tier at 10.2; 4 of 4 tiers held, ref 9.996, next sale 10.19592" {
		t.Error(msg)
	}
	var data map[string]any
	if json.Unmarshal(out.Events[1].Data, &data) != nil || data["held"] != 4.0 || data["waiting"] != 0.0 || math.Abs(data["levels"].([]any)[0].(float64)-9.996) > 1e-12 {
		t.Errorf("%s", out.Events[1].Data)
	}
	// Candles already read are skipped; a new low with nothing waiting
	// trails the reference.
	again, err := plugintest.RunDetector(t, id, detect, pass(*out.State, `{"step_pct":2,"tiers":4}`, 9.7,
		bar(1, 10, 10.25, 9.98, 10.22), bar(2, 10.22, 10.3, 9.99, 10), bar(3, 10, 10, 9.7, 9.7)))
	if err != nil || kinds(again) != "ref-trail/info/ref-trail:4" || !strings.Contains(again.Events[0].Message, "ref 9.7,") {
		t.Fatalf("%+v %v", again, err)
	}
	// A gap in the candles is reported.
	gap, err := plugintest.RunDetector(t, id, detect, pass(*again.State, `{"step_pct":2,"tiers":4}`, 9.7, bar(10, 9.7, 9.7, 9.7, 9.7)))
	if err != nil || kinds(gap) != "ladder-gap/info/ladder-gap:5" || !strings.Contains(gap.Events[0].Message, "30 minutes") {
		t.Fatalf("%+v %v", gap, err)
	}
	// New parameters restart the ladder; held_tiers 2 leaves two buy-backs.
	re, err := plugintest.RunDetector(t, id, detect, pass(*gap.State, `{"step_pct":3,"tiers":4,"held_tiers":2,"stop_pct":5}`, 9.7, bar(10, 9.7, 9.7, 9.7, 9.7)))
	if err != nil || kinds(re) != "ladder-start/info/ladder-start:6" || !strings.Contains(re.Events[0].Message, "restarted with new parameters") ||
		!strings.Contains(re.Events[0].Message, "2 of 4 tiers held, ref 9.7, next sale 9.991, next buy-back 9.409") {
		t.Fatalf("%+v %v", re, err)
	}
	// A rally stop buys a sold tier back at market.
	s = state{V: version, Config: "step_pct=2 tiers=1 held_tiers=0 ref=0 stop_pct=5", Ref: 10, Waiting: []tier{{Sell: 10, Back: 9.8}}, LastMS: t0, Seq: 9}
	raw, _ := json.Marshal(s)
	stop, err := plugintest.RunDetector(t, id, detect, pass(raw, `{"tiers":1,"held_tiers":0,"stop_pct":5}`, 10.6, bar(0, 10, 10, 10, 10), bar(1, 10, 10.6, 10, 10.6)))
	if err != nil || kinds(stop) != "tier-stop/action/tier-stop:10" || !strings.Contains(stop.Events[0].Message, "near 10.6; 1 of 1 tiers held, ref 10.6, next sale 10.812") {
		t.Fatalf("%+v %v", kinds(stop), err)
	}
	// Refusals.
	for p, rule := range map[string]string{`{"tiers":2,"held_tiers":3}`: "exceeds_tiers", `{"step_pct":0.1}`: "out_of_range"} {
		if _, err := plugintest.RunDetector(t, id, detect, pass(nil, p, 10, bar(0, 10, 10, 10, 10))); err == nil || !strings.Contains(err.Error(), rule) {
			t.Errorf("%s: %v", p, err)
		}
	}
	if _, err := plugintest.RunDetector(t, id, detect, pass(nil, `{"unknown":1}`, 10, bar(0, 10, 10, 10, 10))); err == nil {
		t.Error("unknown parameter accepted")
	}
	if _, err := plugintest.RunDetector(t, id, detect, pass(nil, `{}`, 10, bar(0, 10, 9, 11, 10))); err == nil || !strings.Contains(err.Error(), "invalid_candle") {
		t.Errorf("invalid candle: %v", err)
	}
}
