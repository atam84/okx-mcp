package watch

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/atam84/okx-mcp/sdk/go"
	"okx-mcp/internal/datastore"
)

func TestPluginSpecs(t *testing.T) {
	for in, want := range map[string]string{"plugin:tier-ladder-detector": "plugin:tier-ladder-detector", "plugin:x1@action": "plugin:x1@action"} {
		d, err := ParseDetector(in)
		if err != nil || d.String() != want || d.Name != PluginDetector {
			t.Errorf("%s: %+v %v", in, d, err)
		}
	}
	for _, in := range []string{"plugin:", "plugin:Bad", "plugin:a:b", "plugin:a@urgent", "plugin"} {
		if _, err := ParseDetector(in); err == nil {
			t.Errorf("%q must be refused", in)
		}
	}
	if _, err := NewEntry("", "SOL-USDT", []string{"plugin:a", "plugin:a@action"}, "user", "", false, 0, t0); err == nil {
		t.Error("one detector per plugin")
	}
	if _, err := NewEntry("", "SOL-USDT", []string{"plugin:a", "plugin:b", "plugin:c", "plugin:d"}, "user", "", false, 0, t0); err == nil {
		t.Error("at most 3 plugin detectors")
	}
	if _, err := NewEntry("", "*", []string{"plugin:a"}, "user", "", false, 0, t0); err == nil {
		t.Error("the * entry takes order-touch only")
	}
	e, err := NewEntry("", "SOL-USDT", []string{"big-move", "plugin:a@action", "plugin:b"}, "user", "", false, 0, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetParams(map[string]json.RawMessage{"a": json.RawMessage(`{ "step_pct": 2 }`)}); err != nil {
		t.Fatal(err)
	}
	if e.Detectors != `["big-move",{"spec":"plugin:a@action","params":{"step_pct":2}},"plugin:b"]` {
		t.Errorf("stored %s", e.Detectors)
	}
	for _, bad := range []map[string]json.RawMessage{{"c": json.RawMessage(`{}`)}, {"a": json.RawMessage(`[1]`)}, {"a": json.RawMessage(`null`)},
		{"a": json.RawMessage(`{"x":"` + strings.Repeat("y", 5000) + `"}`)}} {
		if err := e.SetParams(bad); err == nil {
			t.Errorf("params %s must be refused", bad)
		}
	}
	back, err := Parse(e.WatchEntry)
	if err != nil || len(back.Specs) != 3 || back.Specs[1] != e.Specs[1] || back.Specs[1].Params != `{"step_pct":2}` || back.Specs[2].Params != "" {
		t.Fatalf("%+v %v", back.Specs, err)
	}
	if got := back.Plugins(); strings.Join(got, ",") != "a,b" {
		t.Errorf("plugins %v", got)
	}
	raw, _ := json.Marshal(back)
	if !strings.Contains(string(raw), `"detectors":["big-move","plugin:a@action","plugin:b"]`) || !strings.Contains(string(raw), `"plugin_params":{"a":{"step_pct":2}}`) {
		t.Errorf("view %s", raw)
	}
	if _, err := Parse(datastore.WatchEntry{Detectors: `[{"spec":"plugin:a"}]`}); err == nil {
		t.Error("a stored object needs params")
	}
}

// pluginSource adds a detector plugin to the fake source.
type pluginSource struct {
	*fakeSource
	inputs []plugin.DetectorInput
	reply  func(plugin.Watch) string
}

func (p *pluginSource) Detect(_ context.Context, id string, input []byte) (json.RawMessage, error) {
	var in plugin.DetectorInput
	if err := json.Unmarshal(input, &in); err != nil || id != "levels" {
		return nil, err
	}
	p.inputs = append(p.inputs, in)
	return json.RawMessage(p.reply(in.Watch)), nil
}

func TestPluginPass(t *testing.T) {
	st := openStore(t)
	hourly := func(int) (float64, float64) { return 10, 12000 }
	src := &pluginSource{fakeSource: &fakeSource{bars: map[string][]Bar{"OP-USDT 5m": series("5m", t0, 300, flat(10)), "OP-USDT 1h": series("1h", t0, 120, hourly)},
		last: map[string]float64{"OP-USDT": 10.2}}}
	e, err := NewEntry("op", "OP-USDT", []string{"plugin:levels@action"}, "agent", "", true, 0, t0)
	if err == nil {
		err = e.SetParams(map[string]json.RawMessage{"levels": json.RawMessage(`{"step_pct":2}`)})
	}
	if err == nil {
		_, err = Add(ctx, st, e, false, datastore.OriginCLI)
	}
	if err != nil {
		t.Fatal(err)
	}
	src.reply = func(w plugin.Watch) string {
		n := 1
		if string(w.State) != "null" {
			var s struct{ N int }
			_ = json.Unmarshal(w.State, &s)
			n = s.N + 1
		}
		return `{"events":[{"kind":"tier-sell","severity":"info","message":"tier touched","key":"sell:1","data":{"n":` + string(rune('0'+n)) + `}}],"state":{"N":` + string(rune('0'+n)) + `}}`
	}
	r, err := Run(ctx, st, src, t0)
	if err != nil || len(r.Errors) != 0 || len(r.Events) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	ev := r.Events[0]
	if ev.Detector != "plugin:levels@action" || ev.Severity != Action || ev.Kind != "tier-sell" || ev.Key != "op:plugin:levels:OP-USDT:sell:1" || string(ev.Data) != `{"n":1}` {
		t.Errorf("event %+v", ev)
	}
	in := src.inputs[0].Watch
	if in.Entry != "op" || in.Instrument != "OP-USDT" || string(in.Params) != `{"step_pct":2}` || string(in.State) != "null" || in.LastPrice != 10.2 ||
		len(in.M5) != 200 || len(in.H1) != 100 || in.M5[199].Close != 10.2 || in.NowMS != t0.UnixMilli() || in.SinceMS != t0.Add(-firstScan).UnixMilli() || !in.Held {
		t.Errorf("input %+v", in)
	}
	// The state comes back; the same key stays quiet for 4 hours.
	later := t0.Add(5 * time.Minute)
	src.bars = map[string][]Bar{"OP-USDT 5m": series("5m", later, 300, flat(10)), "OP-USDT 1h": series("1h", later, 120, hourly)}
	if r, err = Run(ctx, st, src, later); err != nil || len(r.Events) != 0 || len(r.Errors) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	if got := string(src.inputs[1].Watch.State); got != `{"N":1}` || src.inputs[1].Watch.SinceMS != t0.UnixMilli() {
		t.Errorf("state %s", got)
	}
	// A null state keeps the previous one; a result that breaks a limit is
	// rejected whole and reported on the entry.
	src.reply = func(plugin.Watch) string { return `{"events":[],"state":null}` }
	later = later.Add(5 * time.Minute)
	src.bars = map[string][]Bar{"OP-USDT 5m": series("5m", later, 300, flat(10)), "OP-USDT 1h": series("1h", later, 120, hourly)}
	if _, err = Run(ctx, st, src, later); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := st.WatchState(ctx, "entry:op:plugin:levels:OP-USDT"); v != `{"N":2}` {
		t.Errorf("kept state %q", v)
	}
	for _, bad := range []string{`{"events":[{"kind":"Bad","message":"m","key":"k"}]}`, `{"events":[{"kind":"k","message":"a\nb","key":"k"}]}`,
		`{"events":[{"kind":"k","message":"m","key":"k","cooldown_minutes":20000}]}`, `{"events":[],"state":[1]}`,
		`{"events":[{"kind":"k","message":"m","key":"k","data":[1]}]}`, `{"events":[],"extra":1}`} {
		src.reply = func(plugin.Watch) string { return bad }
		r, err := Run(ctx, st, src, later)
		if err != nil || len(r.Events) != 0 {
			t.Fatal(r, err)
		}
		list, _ := Load(ctx, st)
		if !strings.Contains(list[0].LastError, "invalid detector result") {
			t.Errorf("%s: %q", bad, list[0].LastError)
		}
	}
	// A source that cannot run plugins reports the detector.
	if _, err := Run(ctx, st, src.fakeSource, later); err != nil {
		t.Fatal(err)
	}
	if list, _ := Load(ctx, st); !strings.Contains(list[0].LastError, "plugin detectors cannot run here") {
		t.Errorf("%q", list[0].LastError)
	}
}

// A plugin detector gets 250 closed hours and indicators; a pair without
// that history keeps the ordinary 99, without indicators.
func TestPluginHistory(t *testing.T) {
	st := openStore(t)
	hourly := func(i int) (float64, float64) { return 10 + float64(i%7), 12000 }
	src := &pluginSource{fakeSource: &fakeSource{bars: map[string][]Bar{"OP-USDT 5m": series("5m", t0, 300, flat(10)), "OP-USDT 1h": series("1h", t0, 300, hourly)},
		last: map[string]float64{"OP-USDT": 10.2}}, reply: func(plugin.Watch) string { return `{"events":[]}` }}
	add(t, st, "op", "OP-USDT", []string{"plugin:levels", "rsi"}, false, 0, t0)
	if r, err := Run(ctx, st, src, t0); err != nil || len(r.Errors) != 0 {
		t.Fatal(r, err)
	}
	in := src.inputs[0].Watch
	h1 := in.Indicators["1h"]
	if len(in.H1) != 251 || in.H1[250].Close != 10.2 || h1.Closed.ATR14 == nil || h1.Current.ATR14 != nil || h1.Closed.RSI14 == h1.Current.RSI14 || in.Indicators["5m"].Closed.SMA200 == nil {
		t.Fatalf("%d %+v", len(in.H1), h1)
	}
	src.bars["OP-USDT 1h"] = series("1h", t0, 120, hourly)
	if r, err := Run(ctx, st, src, t0); err != nil || len(r.Errors) != 0 {
		t.Fatal(r, err)
	}
	in = src.inputs[1].Watch
	if _, ok := in.Indicators["1h"]; ok || len(in.H1) != 100 || len(in.M5) != 200 {
		t.Fatalf("%d %v", len(in.H1), in.Indicators)
	}
}

// Changing only @info or @action keeps the plugin's state: starting over,
// its counter would reuse keys still in their cooldown and hide events.
func TestPluginStateSurvivesSeverity(t *testing.T) {
	st := openStore(t)
	src := &pluginSource{fakeSource: &fakeSource{bars: map[string][]Bar{"OP-USDT 5m": series("5m", t0, 300, flat(10)), "OP-USDT 1h": series("1h", t0, 120, flat(10))}}}
	src.reply = func(w plugin.Watch) string {
		n := 1
		if string(w.State) != "null" {
			_, _ = fmt.Sscanf(string(w.State), `{"N":%d}`, &n)
			n++
		}
		return fmt.Sprintf(`{"events":[{"kind":"tier-sell","message":"m","key":"sell:%d"}],"state":{"N":%d}}`, n, n)
	}
	for _, spec := range []string{"plugin:levels", "plugin:levels@action", "plugin:levels@info"} {
		e, err := NewEntry("op", "OP-USDT", []string{spec}, "user", "", false, 0, t0)
		if err == nil {
			_, err = Add(ctx, st, e, true, datastore.OriginCLI)
		}
		if err != nil {
			t.Fatal(err)
		}
		if r, err := Run(ctx, st, src, t0); err != nil || len(r.Events) != 1 {
			t.Fatalf("%s: event hidden: %+v %v", spec, r.Events, err)
		}
	}
	// The same entry ID on another pair starts over, and hides nothing.
	src.bars["ADA-USDT 5m"], src.bars["ADA-USDT 1h"] = series("5m", t0, 300, flat(1)), series("1h", t0, 120, flat(1))
	e, err := NewEntry("op", "ADA-USDT", []string{"plugin:levels"}, "user", "", false, 0, t0)
	if err == nil {
		_, err = Add(ctx, st, e, true, datastore.OriginCLI)
	}
	if err != nil {
		t.Fatal(err)
	}
	if r, err := Run(ctx, st, src, t0); err != nil || len(r.Events) != 1 {
		t.Fatalf("another pair: event hidden: %+v %v", r.Events, err)
	}
	// A state stored by 1.3.0-beta under the full specification is read.
	if err := st.SetWatchState(ctx, map[string]string{"entry:old:plugin:levels@action:OP-USDT": `{"N":7}`}, t0); err != nil {
		t.Fatal(err)
	}
	add(t, st, "old", "OP-USDT", []string{"plugin:levels@action"}, false, 0, t0)
	if _, err := Run(ctx, st, src, t0); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := st.WatchState(ctx, "entry:old:plugin:levels:OP-USDT"); v != `{"N":8}` {
		t.Fatalf("state %q", v)
	}
}
