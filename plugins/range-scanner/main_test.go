package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atam84/okx-mcp/sdk/go"
	"github.com/atam84/okx-mcp/sdk/go/plugintest"
)

func near(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9*math.Max(1, math.Abs(want)) {
		t.Errorf("%s = %.12g, want %.12g", name, got, want)
	}
}

// testdata/grid_scan_reference.json is grid_scan.py's analyze() on the
// synthetic candles, run from a copy with python3 -I -B: the same numbers
// up to floating-point rounding.
func TestMatchesGridScan(t *testing.T) {
	raw, err := os.ReadFile("testdata/grid_scan_reference.json")
	if err != nil {
		t.Fatal(err)
	}
	var ref struct {
		Steps   []float64
		Results map[string]*struct {
			measures
			Grids []Grid
		}
	}
	if err := json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	for id, want := range ref.Results {
		cs := series[id]()
		cs = cs[max(0, len(cs)-60*24):]
		if want == nil {
			if len(cs) >= minHours {
				t.Errorf("%s: grid_scan.py skipped it", id)
			}
			continue
		}
		got := measure(cs)
		if got.Days != want.Days {
			t.Errorf("%s days %d, want %d", id, got.Days, want.Days)
		}
		for _, f := range []struct {
			name      string
			got, want float64
		}{{"last", got.Last, want.Last}, {"change", got.ChangePct, want.ChangePct}, {"range", got.AvgDailyRangePct, want.AvgDailyRangePct},
			{"vol30", got.DailyVol30dPct, want.DailyVol30dPct}, {"er", got.EfficiencyRatio, want.EfficiencyRatio}, {"volume", got.AvgDailyVolumeUSDT, want.AvgDailyVolumeUSDT}} {
			near(t, id+" "+f.name, f.got, f.want)
		}
		for i, step := range ref.Steps {
			g, w := grid(cs, step, 0.35, 100, 0.0008), want.Grids[i]
			if g.Levels != w.Levels || g.Buys != w.Buys || g.Sells != w.Sells {
				t.Errorf("%s step %g: %d levels %d buys %d sells, want %d %d %d", id, step, g.Levels, g.Buys, g.Sells, w.Levels, w.Buys, w.Sells)
			}
			for _, f := range []struct {
				name      string
				got, want float64
			}{{"low", g.Range[0], w.Range[0]}, {"high", g.Range[1], w.Range[1]}, {"realized", g.RealizedUSDT, w.RealizedUSDT}, {"final", g.FinalValue, w.FinalValue},
				{"hold", g.HoldValue, w.HoldValue}, {"edge", g.EdgeVsHold, w.EdgeVsHold}, {"inside", g.TimeInsidePct, w.TimeInsidePct}} {
				near(t, fmt.Sprintf("%s %g %s", id, step, f.name), f.got, f.want)
			}
		}
	}
	if len(ref.Results) != len(series) {
		t.Fatalf("%d reference results for %d series", len(ref.Results), len(series))
	}
}

// A ladder that sells into a rise and buys back on the way down, worked by
// hand: one tier of 100 coins at 1, step 10 %, no fee.
func TestLadderByHand(t *testing.T) {
	bar := func(o, h, l, c float64) plugin.Bar { return plugin.Bar{Open: o, High: h, Low: l, Close: c} }
	cs := []plugin.Bar{bar(1, 1.1, 1, 1.1), bar(1.1, 1.1, 0.99, 0.99), bar(0.99, 0.99, 0.8, 0.85), bar(0.85, 0.94, 0.85, 0.94)}
	l := ladder(cs, 0.1, 1, 100, 0)
	// Sold at 1.1, bought back at 0.99 (+11 USDT), then the ref trails down
	// to 0.8 and the tier sells again at 0.88, still sold at the end.
	if l.Sells != 2 || l.Buybacks != 1 || l.SoldAtEnd != 1 {
		t.Fatalf("%+v", l)
	}
	near(t, "realized", l.RealizedUSDT, 11)
	near(t, "final", l.FinalValue, 11+88)
	near(t, "hold", l.HoldValue, 94)
	// Above the last sale with every tier sold, the last hour is out of range.
	near(t, "inside", l.TimeInsidePct, 75)
	// Each tier buys back only what it sold: never more coin than at start.
	l = ladder(series["DOWN-USDT"](), 0.02, 4, 100, 0.001)
	if l.Sells < l.Buybacks || l.Sells-l.Buybacks != l.SoldAtEnd || l.Sells == 0 {
		t.Fatalf("%+v", l)
	}
}

var asOf = scanStart.Add(1440 * time.Hour)

func ticker(last, bidUSDT, askUSDT, spreadBps, volume float64) *plugin.Ticker {
	bid := last
	ask := last * (1 + spreadBps/10000)
	return &plugin.Ticker{Time: asOf, Last: last, Bid: bid, BidSize: bidUSDT / bid, Ask: ask, AskSize: askUSDT / ask, Volume24hUSDT: volume}
}

// good is FLAT-USDT with a deep, liquid book: it passes every check.
func good(id, base string) plugin.MarketInstrument {
	cs := series["FLAT-USDT"]()
	last := cs[len(cs)-1].Close
	return plugin.MarketInstrument{Instrument: id, Base: base, Category: "crypto", State: "live", Ticker: ticker(last, 900, 1200, 4, 8e6),
		Candles: map[string]plugin.Series{"1h": {Bars: cs}}}
}

func market(rows ...plugin.MarketInstrument) plugin.Market {
	return plugin.Market{AsOf: asOf, Days: 60, NewsChecked: true, UnlocksChecked: true, Instruments: rows}
}

func pct(v float64) *float64 { return &v }

func TestRejectionReasons(t *testing.T) {
	cases := []struct {
		reason string
		in     input
		change func(*plugin.MarketInstrument)
	}{
		{"excluded_category", input{}, func(r *plugin.MarketInstrument) { r.Base = "PEPE" }},
		{"excluded_category", input{}, func(r *plugin.MarketInstrument) { r.Category = "stocks" }},
		{"excluded_category", input{ExtraAssets: map[string][]string{"wrapped": {"ABC"}}}, func(*plugin.MarketInstrument) {}},
		{"not_live", input{}, func(r *plugin.MarketInstrument) { r.State = "suspend" }},
		{"downtrend", input{}, func(r *plugin.MarketInstrument) { r.Candles["1h"] = plugin.Series{Bars: series["DOWN-USDT"]()} }},
		{"trending", input{}, func(r *plugin.MarketInstrument) { r.Candles["1h"] = plugin.Series{Bars: series["UP-USDT"]()} }},
		{"few_round_trips", input{MinRoundTripsDay: pct(20)}, func(*plugin.MarketInstrument) {}},
		{"no_ticker", input{}, func(r *plugin.MarketInstrument) { r.Ticker = nil }},
		{"invalid_book", input{}, func(r *plugin.MarketInstrument) { r.Ticker.Bid = 0 }},
		{"low_volume", input{}, func(r *plugin.MarketInstrument) { r.Ticker.Volume24hUSDT = 2e6 }},
		{"wide_spread", input{}, func(r *plugin.MarketInstrument) { r.Ticker.Ask *= 1.003 }},
		{"insufficient_depth", input{}, func(r *plugin.MarketInstrument) { r.Ticker.BidSize /= 30 }},
		{"insufficient_depth", input{SizeUSDT: pct(1000)}, func(*plugin.MarketInstrument) {}},
		{"risk_news", input{}, func(r *plugin.MarketInstrument) {
			r.News = []plugin.NewsItem{{Published: asOf.AddDate(0, 0, -3), Category: "SECURITY", Source: "okx", Title: "ABC bridge exploit"}}
		}},
		{"token_unlock", input{}, func(r *plugin.MarketInstrument) {
			r.Unlocks = []plugin.Unlock{{Time: asOf.AddDate(0, 0, 9), PctCirculating: pct(2.4), Source: "manual"}}
		}},
		{"token_unlock_conflict", input{}, func(r *plugin.MarketInstrument) {
			r.Unlocks = []plugin.Unlock{{Time: asOf.AddDate(0, 0, 9), PctCirculating: pct(0.3), Source: "manual", Conflict: true}}
		}},
		{"token_unlock_unknown_size", input{}, func(r *plugin.MarketInstrument) {
			r.Unlocks = []plugin.Unlock{{Time: asOf.AddDate(0, 0, 9), Quantity: pct(5e6), Source: "manual"}}
		}},
	}
	for _, c := range cases {
		row := good("ABC-USDT", "ABC")
		c.change(&row)
		out, err := analyze(c.in, market(row))
		if err != nil || len(out.Results) != 1 || out.Passed != 0 {
			t.Fatalf("%s: %+v %v", c.reason, out, err)
		}
		if r := out.Results[0]; r.Passed || !slices.Equal(r.Reasons, []string{c.reason}) {
			t.Errorf("%s: %v", c.reason, r.Reasons)
		}
	}
	// What lies outside the windows, or is no risk, changes nothing.
	row := good("ABC-USDT", "ABC")
	row.News = []plugin.NewsItem{{Published: asOf.AddDate(0, 0, -20), Category: "DELISTING"}, {Published: asOf.AddDate(0, 0, -1), Category: "LISTING"}}
	row.Unlocks = []plugin.Unlock{{Time: asOf.AddDate(0, 0, 20), PctCirculating: pct(9)}, {Time: asOf.AddDate(0, 0, 2), PctCirculating: pct(0.4)}}
	out, err := analyze(input{}, market(row))
	if err != nil || !out.Results[0].Passed || len(out.Results[0].Unlocks) != 1 || out.Passed != 1 {
		t.Fatalf("%+v %v", out.Results[0], err)
	}
	// An empty exclusion list lets every category through.
	row = good("PEPE-USDT", "PEPE")
	if out, _ := analyze(input{Exclude: []string{}}, market(row)); !out.Results[0].Passed || out.Results[0].Category != "memecoins" {
		t.Fatalf("%+v", out.Results[0])
	}
}

func TestSkippedAndNotes(t *testing.T) {
	short := good("SHORT-USDT", "SHORT")
	short.Candles["1h"] = plugin.Series{Bars: series["SHORT-USDT"]()}
	m := market(good("ABC-USDT", "ABC"), short)
	m.Unavailable = []plugin.Unavailable{{Instrument: "NOPE-USDT", Reason: "unknown_instrument"}}
	m.UnlocksChecked = false
	m.Notes = []string{"from the core"}
	out, err := analyze(input{}, m)
	want := []skipped{{"NOPE-USDT", "unknown_instrument"}, {"SHORT-USDT", "insufficient_history"}}
	if err != nil || out.Evaluated != 1 || !slices.Equal(out.Skipped, want) || out.UnlocksChecked || len(out.Notes) != 2 || !strings.Contains(out.Notes[1], "unlocks were not checked") {
		t.Fatalf("%+v %v", out, err)
	}
	if _, err := analyze(input{}, plugin.Market{}); err == nil {
		t.Fatal("accepted market data without a time")
	}
}

func TestBadInput(t *testing.T) {
	for _, in := range []input{
		{Steps: []float64{}}, {Steps: []float64{0.001}}, {Steps: []float64{0.02, 0.02, 0.02, 0.02, 0.02, 0.02, 0.02}}, {Mode: "short"},
		{Exclude: []string{"nfts"}}, {ExtraAssets: map[string][]string{"tokenized_stocks": {"ABC"}}}, {SizeUSDT: pct(0)},
		{FeeRate: pct(-0.001)}, {MaxSpreadBps: pct(math.NaN())}, {Tiers: new(int)}, {UnlockDays: new(int)}, {RiskNewsDays: new(int)},
	} {
		if _, err := analyze(in, market(good("ABC-USDT", "ABC"))); err == nil {
			t.Errorf("accepted %+v", in)
		}
	}
}

// The spec's real example: on 21 December only STRK and HYPE swung often,
// flat and with volume, and both were rejected for the depth at 50 USDT and
// their monthly unlocks. With those data supplied, the scanner says so.
func TestStrkAndHype(t *testing.T) {
	var rows []plugin.MarketInstrument
	for _, base := range []string{"STRK", "HYPE"} {
		r := good(base+"-USDT", base)
		r.Ticker.BidSize, r.Ticker.AskSize = 30/r.Ticker.Bid, 2000/r.Ticker.Ask
		r.Unlocks = []plugin.Unlock{{Time: asOf.AddDate(0, 0, 5), Quantity: pct(1.2e8), PctCirculating: pct(2.6), Category: "team", Source: "manual"}}
		rows = append(rows, r)
	}
	rows = append(rows, good("OK-USDT", "OK"))
	out, err := plugintest.RunMarket(t, id, analyze, input{Instruments: []string{"STRK-USDT", "HYPE-USDT", "OK-USDT"}}, market(rows...))
	if err != nil || out.Passed != 1 || out.Results[0].Instrument != "OK-USDT" {
		t.Fatalf("%+v %v", out, err)
	}
	for _, r := range out.Results[1:] {
		if !slices.Equal(r.Reasons, []string{"insufficient_depth", "token_unlock"}) || r.Liquidity.LevelRatio >= 1 {
			t.Errorf("%s: %v %+v", r.Instrument, r.Reasons, r.Liquidity)
		}
	}
}

func TestModesAndSize(t *testing.T) {
	var rows []plugin.MarketInstrument
	for i := range 100 {
		r := good(fmt.Sprintf("C%03d-USDT", i), fmt.Sprintf("C%03d", i))
		r.Candles["1d"] = plugin.Series{Bars: daysOf(r.Candles["1h"].Bars)}
		for j := range 8 {
			r.News = append(r.News, plugin.NewsItem{Published: asOf.Add(-time.Duration(j) * time.Hour), Category: "SECURITY", Source: "okx", Title: strings.Repeat("<", 200)})
			r.Unlocks = append(r.Unlocks, plugin.Unlock{Time: asOf.AddDate(0, 0, j), Quantity: pct(1), PctCirculating: pct(1), Source: strings.Repeat("s", 40)})
		}
		rows = append(rows, r)
	}
	steps := []float64{0.01, 0.02, 0.03, 0.05, 0.08, 0.13}
	out, err := analyze(input{Steps: steps}, market(rows...))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	if len(raw) >= 1<<20 || len(out.Results[0].Grids) != 6 || len(out.Results[0].Ladders) != 6 || len(out.Results[0].RiskNews) != maxNews || len(out.Results[0].Unlocks) != maxListed {
		t.Fatalf("%d bytes", len(raw))
	}
	t.Logf("100 instruments, 6 steps, both modes: %d bytes", len(raw))
	r := out.Results[0]
	if r.VsSMA7Pct == nil || r.VsSMA50Pct == nil || math.Abs(*r.VsSMA7Pct) > 50 {
		t.Fatalf("%v %v", r.VsSMA7Pct, r.VsSMA50Pct)
	}
	// Invalid daily candles leave the averages out rather than break the output.
	z := good("Z-USDT", "Z")
	z.Candles["1d"] = plugin.Series{Bars: make([]plugin.Bar, 60)}
	if out, err := analyze(input{}, market(z)); err != nil || out.Results[0].VsSMA50Pct != nil {
		t.Fatal(err)
	}
	for mode, want := range map[string][2]int{"sell_first": {0, 3}, "usdt_start": {3, 0}} {
		out, err := analyze(input{Mode: mode}, market(good("ABC-USDT", "ABC")))
		if r := out.Results[0]; err != nil || len(r.Grids) != want[0] || len(r.Ladders) != want[1] || r.Score <= 0 || len(r.RoundTripsPerDay) != 3 {
			t.Fatalf("%s: %+v %v", mode, r, err)
		}
	}
}

func daysOf(cs []plugin.Bar) []plugin.Bar {
	var out []plugin.Bar
	for i, d := range daily(cs) {
		out = append(out, plugin.Bar{OpenMS: int64(i), Open: d.open, High: d.high, Low: d.low, Close: d.close})
	}
	return out
}

// Results come passed first, then by score, as grid_scan.py ranks them.
func TestRanking(t *testing.T) {
	a, b, c := good("A-USDT", "A"), good("B-USDT", "B"), good("C-USDT", "C")
	b.Candles["1h"] = plugin.Series{Bars: series["DOWN-USDT"]()}
	c.Candles["1h"] = plugin.Series{Bars: synthetic(19, 1440, 25000, 300, 0)}
	out, err := analyze(input{Mode: "usdt_start"}, market(b, c, a))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range out.Results {
		got = append(got, r.Instrument)
	}
	if !slices.Equal(got, []string{"A-USDT", "C-USDT", "B-USDT"}) || out.Results[0].Score <= out.Results[1].Score {
		t.Fatalf("%v %v", got, out.Results[0].Score)
	}
}
