package watch

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	model "github.com/atam84/okx-mcp/sdk/go/news"
	"okx-mcp/internal/bars"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/news"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 12, 19, 12, 0, 7, 0, time.UTC)
)

func TestParseDetector(t *testing.T) {
	good := map[string]string{
		"price-cross:65.16:up":               "price-cross:65.16:up",
		"big-move":                           "big-move",
		"big-move:2:3@info":                  "big-move:2:3@info",
		"rsi":                                "rsi:25:-8:78:10",
		"rsi:20:-10:80:12@action":            "rsi:20:-10:80:12@action",
		"volume-spike":                       "volume-spike:4:2",
		"daily-close-level:1.2:below:1d_okx": "daily-close-level:1.2:below:1d_okx",
		"regime:50:1d_okx":                   "regime:50:1d_okx",
		"news-risk":                          "news-risk",
		"order-touch":                        "order-touch",
		"range-swing:2:1":                    "range-swing:2:1:48",
		"range-swing:3:0.5:24":               "range-swing:3:0.5:24",
	}
	for in, want := range good {
		d, err := ParseDetector(in)
		if err != nil || d.String() != want {
			t.Errorf("%s: %v %q", in, err, d.String())
		}
		if again, err := ParseDetector(d.String()); err != nil || again != d {
			t.Errorf("%s does not round-trip: %+v %+v %v", in, d, again, err)
		}
	}
	for _, in := range []string{"", "price-cross:65", "price-cross:-1:up", "price-cross:1:sideways", "big-move:2",
		"rsi:80:-8:20:10", "daily-close-level:1:below", "daily-close-level:1:below:4h", "regime:1:1d", "regime:50:1h",
		"news-risk:1", "drawdown-near", "range-swing:2:1:200", "big-move@urgent", "big-move:NaN:1", "big-move:Inf:1"} {
		if _, err := ParseDetector(in); err == nil {
			t.Errorf("%q must be refused", in)
		}
	}
}

func TestNewEntry(t *testing.T) {
	e, err := NewEntry("", "sol-usdt", []string{"big-move", " rsi "}, "agent", "stop F SOL-12", true, 7*24*time.Hour, t0)
	if err != nil || e.ID != "SOL-USDT" || e.Instrument != "SOL-USDT" || e.ExpiresMS != t0.Add(7*24*time.Hour).UnixMilli() ||
		e.Detectors != `["big-move","rsi:25:-8:78:10"]` || !e.Held {
		t.Fatalf("%+v %v", e, err)
	}
	if e, err := NewEntry("", "*", []string{"order-touch"}, "user", "", false, 0, t0); err != nil || e.ID != "orders" || e.ExpiresMS != 0 {
		t.Fatalf("%+v %v", e, err)
	}
	for name, args := range map[string][]any{
		"bad pair":       {"", "SOL-USD", []string{"big-move"}, "user", "", 0 * time.Second},
		"swap":           {"", "SOL-USDT-SWAP", []string{"big-move"}, "user", "", 0 * time.Second},
		"source":         {"", "SOL-USDT", []string{"big-move"}, "robot", "", 0 * time.Second},
		"no detector":    {"", "SOL-USDT", []string{}, "user", "", 0 * time.Second},
		"duplicate":      {"", "SOL-USDT", []string{"rsi", "rsi:25:-8:78:10"}, "user", "", 0 * time.Second},
		"star detectors": {"", "*", []string{"big-move"}, "user", "", 0 * time.Second},
		"ttl":            {"", "SOL-USDT", []string{"big-move"}, "user", "", 400 * 24 * time.Hour},
		"note":           {"", "SOL-USDT", []string{"big-move"}, "user", "a\nb", 0 * time.Second},
		"id":             {"no spaces", "SOL-USDT", []string{"big-move"}, "user", "", 0 * time.Second},
	} {
		if _, err := NewEntry(args[0].(string), args[1].(string), args[2].([]string), args[3].(string), args[4].(string), false, args[5].(time.Duration), t0); err == nil {
			t.Errorf("%s must be refused", name)
		}
	}
	raw, _ := json.Marshal(e)
	if !strings.Contains(string(raw), `"detectors":["big-move","rsi:25:-8:78:10"]`) {
		t.Errorf("%s", raw)
	}
}

func TestRSIMatchesWatchPy(t *testing.T) {
	closes := []float64{44.34, 44.09, 44.15, 43.61, 44.33, 44.83, 45.10, 45.42, 45.84, 46.08, 45.89, 46.03, 45.61, 46.28, 46.28, 46.00, 46.03, 46.41, 46.22, 45.64}
	bars := make([]Bar, len(closes))
	for i, c := range closes {
		bars[i] = Bar{Close: c}
	}
	if v := Measure(Snapshot{Last: 45, H1: bars}).RSI1h; v == nil || *v != 57.91502067008556 {
		t.Fatalf("%v", v)
	}
	if Measure(Snapshot{Last: 45, H1: bars[:14]}).RSI1h != nil {
		t.Fatal("14 closes are not enough")
	}
}

// series builds n bars of a frame ending at the last close before at.
func series(frame string, at time.Time, n int, f func(i int) (float64, float64)) []Bar {
	step := bars.Steps[frame].Milliseconds()
	end := bars.LastClose(at, frame).UnixMilli()
	out := make([]Bar, n)
	for i := range out {
		c, v := f(i)
		prev := c
		if i > 0 {
			prev = out[i-1].Close
		}
		out[i] = Bar{OpenMS: end - int64(n-i)*step, Open: prev, High: max(prev, c) * 1.001, Low: min(prev, c) * 0.999, Close: c, VolumeQuote: v}
	}
	return out
}

func flat(price float64) func(int) (float64, float64) {
	return func(int) (float64, float64) { return price, 1000 }
}

type fakeSource struct {
	bars   map[string][]Bar
	last   map[string]float64
	orders []datastore.JournalOrder
	items  map[string][]news.Item
	fail   map[string]bool
	reads  []string
}

func (f *fakeSource) Window(_ context.Context, inst, frame string, count int, asOf time.Time) ([]Bar, error) {
	f.reads = append(f.reads, inst+" "+frame)
	if f.fail[inst] {
		return nil, errors.New("OKX unavailable")
	}
	step := bars.Steps[frame].Milliseconds()
	end := bars.LastClose(asOf, frame).UnixMilli()
	var out []Bar
	for _, b := range f.bars[inst+" "+frame] {
		if b.OpenMS < end && b.OpenMS >= end-int64(count)*step {
			out = append(out, b)
		}
	}
	return out, nil
}

func (f *fakeSource) Last(_ context.Context, insts []string) (map[string]float64, error) {
	return f.last, nil
}

func (f *fakeSource) Orders(context.Context) ([]datastore.JournalOrder, error) { return f.orders, nil }

func (f *fakeSource) News(_ context.Context, assets []string, since, asOf int64) (map[string][]news.Item, error) {
	return f.items, nil
}

func snap(inst string, m5, h1 []Bar, last float64, since int64) Snapshot {
	m5 = append(append([]Bar{}, m5...), Bar{OpenMS: bars.LastClose(t0, "5m").UnixMilli(), Open: last, High: last, Low: last, Close: last})
	h1 = append(append([]Bar{}, h1...), Bar{OpenMS: bars.LastClose(t0, "1h").UnixMilli(), Open: last, High: last, Low: last, Close: last})
	return Snapshot{Instrument: inst, Last: last, M5: m5, H1: h1, Since: since, Now: t0, Daily: map[string][]Bar{}}
}

func run(t *testing.T, d string, e Entry, in Input) Output {
	t.Helper()
	det, err := ParseDetector(d)
	if err != nil {
		t.Fatal(err)
	}
	in.Entry = e
	in.Metrics = Measure(in.Snapshot)
	out, err := Evaluate(det, in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func kinds(out Output) string {
	var s []string
	for _, a := range out.Alerts {
		s = append(s, a.Kind+"/"+a.Severity+"/"+a.Key)
	}
	return strings.Join(s, " ")
}

func TestDetectors(t *testing.T) {
	sol := Entry{WatchEntry: datastore.WatchEntry{ID: "SOL-USDT", Instrument: "SOL-USDT"}}
	held := sol
	held.Held = true
	h1 := series("1h", t0, 99, flat(100))
	// A 6 % fall over the last hour of 5-minute candles.
	m5 := series("5m", t0, 99, func(i int) (float64, float64) {
		if i >= 87 {
			return 100 - float64(i-86)*0.5, 1000
		}
		return 100, 1000
	})
	s := snap("SOL-USDT", m5, h1, 94, t0.Add(-65*time.Minute).UnixMilli())
	if got := kinds(run(t, "big-move", sol, Input{Snapshot: s})); got != "big-move/action/SOL-USDT:move1h:down" {
		t.Errorf("fall: %s", got)
	}
	up := snap("SOL-USDT", series("5m", t0, 99, flat(100)), h1, 106, 0)
	if got := kinds(run(t, "big-move", sol, Input{Snapshot: up})); got != "big-move/info/SOL-USDT:move1h:up" {
		t.Errorf("rise, not held: %s", got)
	}
	if got := kinds(run(t, "big-move", held, Input{Snapshot: up})); got != "big-move/action/SOL-USDT:move1h:up" {
		t.Errorf("rise, held: %s", got)
	}
	if got := kinds(run(t, "big-move@info", held, Input{Snapshot: up})); got != "big-move/info/SOL-USDT:move1h:up" {
		t.Errorf("severity override: %s", got)
	}
	btc := snap("BTC-USDT", series("5m", t0, 99, flat(100)), h1, 103.5, 0)
	btc.Instrument = "BTC-USDT"
	if got := kinds(run(t, "big-move", sol, Input{Snapshot: btc})); got != "big-move/info/SOL-USDT:move1h:up" {
		t.Errorf("major threshold 3 %%: %s", got)
	}
	if got := kinds(run(t, "big-move:4:9", sol, Input{Snapshot: btc})); got != "" {
		t.Errorf("custom threshold: %s", got)
	}

	// RSI: a steady fall of 10 % over 24 h is oversold.
	fall := series("1h", t0, 99, func(i int) (float64, float64) { return 200 - float64(i), 1000 })
	dip := snap("SOL-USDT", series("5m", t0, 99, flat(102)), fall, 101.5, 0)
	if got := kinds(run(t, "rsi", sol, Input{Snapshot: dip})); got != "oversold-dip/action/SOL-USDT:dip" {
		t.Errorf("dip: %s %+v", got, Measure(dip))
	}
	if got := kinds(run(t, "rsi@info", sol, Input{Snapshot: dip})); got != "oversold-dip/info/SOL-USDT:dip" {
		t.Errorf("dip info: %s", got)
	}
	rise := series("1h", t0, 99, func(i int) (float64, float64) { return 100 + float64(i), 1000 })
	spike := snap("SOL-USDT", series("5m", t0, 99, flat(198)), rise, 199, 0)
	if got := kinds(run(t, "rsi", sol, Input{Snapshot: spike})); got != "overbought-spike/info/SOL-USDT:spike" {
		t.Errorf("spike: %s", got)
	}
	if out := run(t, "rsi", held, Input{Snapshot: spike}); out.Alerts[0].Severity != Action || out.Alerts[0].Cooldown != 24*time.Hour {
		t.Errorf("held spike: %+v", out.Alerts)
	}

	// Volume: the last hour traded 5 times the hourly average and moved 6 %.
	loud := series("5m", t0, 99, func(i int) (float64, float64) {
		if i >= 88 {
			return 100 - float64(i-87)*0.5, 5000 * 12 / 11.0
		}
		return 100, 1000
	})
	vs := snap("SOL-USDT", loud, series("1h", t0, 99, func(int) (float64, float64) { return 100, 12000 }), 94, 0)
	m := Measure(vs)
	if m.VolRatio == nil || math.Abs(*m.VolRatio-5) > 1e-9 {
		t.Fatalf("volume ratio %+v", m)
	}
	if got := kinds(run(t, "volume-spike", sol, Input{Snapshot: vs})); got != "volume-spike/info/SOL-USDT:vol" {
		t.Errorf("volume: %s", got)
	}
	if got := kinds(run(t, "volume-spike:6:2", sol, Input{Snapshot: vs})); got != "" {
		t.Errorf("volume threshold: %s", got)
	}

	// Daily close under a level, keyed by the candle's day.
	daily := snap("SOL-USDT", m5, h1, 94, 0)
	daily.Daily["1d_okx"] = series("1d_okx", t0, 3, func(i int) (float64, float64) { return []float64{130, 125, 119}[i], 1 })
	if got := kinds(run(t, "daily-close-level:120:below:1d_okx", sol, Input{Snapshot: daily})); got != "daily-close-level/action/SOL-USDT:close:120:below:1d_okx:2026-12-18T16" {
		t.Errorf("daily close: %s", got)
	}
	if got := kinds(run(t, "daily-close-level:120:above:1d_okx", sol, Input{Snapshot: daily})); got != "" {
		t.Errorf("daily close above: %s", got)
	}
	if _, err := Evaluate(Detector{Name: "daily-close-level", Frame: "1d"}, Input{Entry: sol, Snapshot: daily}); err == nil {
		t.Error("a missing daily series is an error")
	}

	// Regime: the first pass records it, a change raises regime-flip.
	daily.Daily["1d_okx"] = series("1d_okx", t0, 55, func(i int) (float64, float64) { return 100 + float64(i), 1 })
	out := run(t, "regime:50:1d_okx", sol, Input{Snapshot: daily})
	if len(out.Alerts) != 0 || out.State != "bull" {
		t.Errorf("first regime: %+v", out)
	}
	if out = run(t, "regime:50:1d_okx", sol, Input{Snapshot: daily, State: "bear"}); kinds(out) != "regime-flip/action/SOL-USDT:regime:1d_okx:2026-12-18T16" ||
		!strings.Contains(out.Alerts[0].Message, "regime is now BULL (was bear)") {
		t.Errorf("flip: %+v", out)
	}

	// Price crossing needs the previous price.
	cross := snap("SOL-USDT", series("5m", t0, 99, flat(64)), h1, 66, t0.Add(-5*time.Minute).UnixMilli())
	if out = run(t, "price-cross:65:up", sol, Input{Snapshot: cross}); len(out.Alerts) != 0 || out.State != "66" {
		t.Errorf("first cross: %+v", out)
	}
	if got := kinds(run(t, "price-cross:65:up", sol, Input{Snapshot: cross, State: "64"})); got != "price-cross/action/SOL-USDT:cross:65:up" {
		t.Errorf("cross: %s", got)
	}
	if got := kinds(run(t, "price-cross:65:down", sol, Input{Snapshot: cross, State: "64"})); got != "" {
		t.Errorf("wrong direction: %s", got)
	}

	// Orders: the range of the last hour, since the previous pass, is 93.9-100.1.
	orders := []datastore.JournalOrder{
		{Kind: "order", OrderID: "1", Side: "buy", Price: "95", Tag: "T-SOL-1"},
		{Kind: "order", OrderID: "2", Side: "buy", Price: "90"},
		{Kind: "order", OrderID: "3", Side: "sell", Price: "100"},
		{Kind: "algo", OrderID: "4", Side: "sell", OrdType: "oco", TriggerPrice: "94.5", TPTrigger: "110", SLTrigger: "94.5"},
		{Kind: "algo", OrderID: "5", Side: "buy", OrdType: "trigger", TriggerPrice: "97"},
		{Kind: "algo", OrderID: "6", Side: "sell", OrdType: "move_order_stop", TriggerPrice: "95"},
		{Kind: "order", ClientID: "c7", Side: "sell", Price: ""},
	}
	out = run(t, "order-touch", sol, Input{Snapshot: s, Orders: orders})
	if got := kinds(out); got != "order-touch/action/SOL-USDT:fill:order:1 order-touch/action/SOL-USDT:fill:order:3 order-touch/action/SOL-USDT:fill:algo:4:sl order-touch/action/SOL-USDT:fill:algo:5" {
		t.Errorf("touches: %s", got)
	}
	if !strings.HasPrefix(out.Alerts[0].Message, "T-SOL-1 order 1 buy @ 95 touched") {
		t.Errorf("message: %s", out.Alerts[0].Message)
	}

	// News: risk categories only, one key per article.
	items := []news.Item{
		{Article: model.Article{URL: "https://example.com/a", Title: "SOL bridge hacked", Source: "x"}, Class: model.Classification{Category: "SECURITY"}},
		{Article: model.Article{URL: "https://example.com/b", Title: "SOL ETF", Source: "x"}, Class: model.Classification{Category: "ETF"}},
	}
	if out = run(t, "news-risk", sol, Input{Snapshot: s, News: items}); len(out.Alerts) != 1 || out.Alerts[0].Kind != "news-risk" || out.Alerts[0].Cooldown != 7*24*time.Hour {
		t.Errorf("news: %+v", out.Alerts)
	}

	// Range: closes alternate 100, 103, 100 ... over 48 h: 47 legs of 3 %.
	zig := series("1h", t0, 99, func(i int) (float64, float64) { return []float64{100, 103}[i%2], 1 })
	rs := snap("SOL-USDT", m5, zig, 100, 0)
	if trips, legs := roundTrips(rs.H1, 0.02, 48); legs != 47 || trips != 23.5 {
		t.Errorf("legs %d trips %v", legs, trips)
	}
	if got := kinds(run(t, "range-swing:2:1", sol, Input{Snapshot: rs})); got != "range-swing/info/SOL-USDT:range:2026-12-19" {
		t.Errorf("range: %s", got)
	}
	if got := kinds(run(t, "range-swing:5:1", sol, Input{Snapshot: rs})); got != "" {
		t.Errorf("range step: %s", got)
	}
}

func openStore(t *testing.T) *datastore.Store {
	t.Helper()
	s, err := datastore.Open(ctx, t.TempDir(), false, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func add(t *testing.T, st *datastore.Store, id, inst string, specs []string, held bool, ttl time.Duration, at time.Time) {
	t.Helper()
	e, err := NewEntry(id, inst, specs, "user", "", held, ttl, at)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Add(ctx, st, e, false, datastore.OriginCLI); err != nil {
		t.Fatal(err)
	}
}

func TestPass(t *testing.T) {
	st := openStore(t)
	// The last hour falls 6 %; the hourly volume is the 5-minute volume times 12.
	fall := func(i int) (float64, float64) {
		if i >= 288 {
			return 100 - float64(i-287)*0.5, 1000
		}
		return 100, 1000
	}
	hourly := func(p float64) func(int) (float64, float64) { return func(int) (float64, float64) { return p, 12000 } }
	at := func(now time.Time, sol, arb float64) map[string][]Bar {
		return map[string][]Bar{
			"SOL-USDT 5m": series("5m", now, 300, fall), "SOL-USDT 1h": series("1h", now, 120, hourly(100)),
			"ARB-USDT 5m": series("5m", now, 300, flat(arb)), "ARB-USDT 1h": series("1h", now, 120, hourly(arb)),
			"BTC-USDT 5m": series("5m", now, 300, flat(90000)), "BTC-USDT 1h": series("1h", now, 120, hourly(90000)),
			"BTC-USDT 1d_okx": series("1d_okx", now, 60, func(i int) (float64, float64) { return 90000 + float64(i)*100, 1 }),
		}
	}
	src := &fakeSource{bars: at(t0, 94, 0.1), last: map[string]float64{"SOL-USDT": 94}, fail: map[string]bool{"BTC-USDT": true},
		orders: []datastore.JournalOrder{{Kind: "order", OrderID: "9", Instrument: "ARB-USDT", Side: "sell", Price: "0.1", State: "live"},
			{Kind: "order", OrderID: "10", Instrument: "ARB-USDT", Side: "sell", Price: "0.1", State: "filled"}}}
	add(t, st, "", "SOL-USDT", []string{"big-move", "rsi", "volume-spike"}, false, 0, t0)
	add(t, st, "", "*", []string{"order-touch"}, false, 0, t0)
	add(t, st, "", "BTC-USDT", []string{"regime:50:1d_okx"}, false, 0, t0)
	add(t, st, "old", "ETH-USDT", []string{"big-move"}, false, time.Hour, t0.Add(-2*time.Hour))
	add(t, st, "quiet", "ETH-USDT", []string{"big-move"}, false, 0, t0)
	if ok, err := st.PauseWatchEntry(ctx, "quiet", true, datastore.OriginCLI, t0); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if e, _ := NewEntry("", "SOL-USDT", []string{"rsi"}, "user", "", false, 0, t0); func() error { _, err := Add(ctx, st, e, false, datastore.OriginCLI); return err }() == nil {
		t.Fatal("an existing ID must need -replace")
	}

	r, err := Run(ctx, st, src, t0)
	if err != nil {
		t.Fatal(err)
	}
	if r.Entries != 4 || r.Active != 3 || len(r.Expired) != 1 || r.Expired[0] != "old" || r.Instruments != 3 || r.Actions != 2 || len(r.Errors) != 1 {
		t.Fatalf("%+v", r)
	}
	var got []string
	for _, e := range r.Events {
		got = append(got, e.Entry+" "+e.Kind+" "+e.Severity)
	}
	if strings.Join(got, ", ") != "SOL-USDT big-move action, orders order-touch action" {
		t.Errorf("events: %v", got)
	}
	for _, e := range r.Events {
		if !json.Valid(e.Data) || e.Time == "" {
			t.Errorf("event view: %+v", e)
		}
	}
	list, _ := Load(ctx, st)
	for _, e := range list {
		switch e.ID {
		case "BTC-USDT":
			if !strings.Contains(e.LastError, "OKX unavailable") || e.LastPassMS != t0.UnixMilli() {
				t.Errorf("failed entry: %+v", e)
			}
		case "SOL-USDT", "orders":
			if e.LastError != "" || e.LastPassMS != t0.UnixMilli() {
				t.Errorf("entry %+v", e)
			}
		case "quiet":
			if e.LastPassMS != 0 {
				t.Errorf("paused entry ran: %+v", e)
			}
		}
	}
	// Five minutes later: same conditions, no repeat inside the cooldown, and
	// BTC, which failed, still reads from its first window.
	src.fail = nil
	src.bars = at(t0.Add(5*time.Minute), 94, 0.1)
	r, err = Run(ctx, st, src, t0.Add(5*time.Minute))
	if err != nil || len(r.Events) != 0 || len(r.Errors) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	if v, ok, _ := st.WatchState(ctx, "entry:BTC-USDT:regime:50:1d_okx:BTC-USDT"); !ok || v != "bull" {
		t.Errorf("regime state %q", v)
	}
	if v, _, _ := st.WatchState(ctx, sinceKey("SOL-USDT")); v != strconv.FormatInt(t0.Add(5*time.Minute).UnixMilli(), 10) {
		t.Errorf("since %q", v)
	}
	// After the 4-hour cooldown the fall still holds and fires again.
	src.bars = at(t0.Add(4*time.Hour), 94, 0.09)
	src.last = map[string]float64{"SOL-USDT": 94, "ARB-USDT": 0.09}
	r, err = Run(ctx, st, src, t0.Add(4*time.Hour+time.Minute))
	if err != nil || len(r.Events) != 1 || r.Events[0].Kind != "big-move" || r.Events[0].ID != 3 {
		t.Fatalf("%+v %v", r.Events, err)
	}
	events, err := st.WatchEvents(ctx, datastore.WatchFilter{After: 1, Severity: Action})
	if err != nil || len(events) != 2 || events[0].ID != 2 {
		t.Fatalf("%+v %v", events, err)
	}
}

func TestGridFillsGaps(t *testing.T) {
	all := series("5m", t0, 99, flat(10))
	gappy := append(append([]Bar{}, all[:40]...), all[42:]...)
	src := &fakeSource{bars: map[string][]Bar{"X-USDT 5m": gappy}}
	got, err := grid(ctx, src, "X-USDT", "5m", 99, t0)
	if err != nil || len(got) != 99 || got[40].OpenMS != all[40].OpenMS || got[40].VolumeQuote != 0 || got[40].Close != 10 {
		t.Fatalf("%v %+v", err, got[40])
	}
	src.bars["X-USDT 5m"] = all[:98]
	if _, err := grid(ctx, src, "X-USDT", "5m", 99, t0); err == nil {
		t.Fatal("the latest closed candle is required")
	}
	src.bars["X-USDT 5m"] = append(append([]Bar{}, all[:30]...), all[50:]...)
	if _, err := grid(ctx, src, "X-USDT", "5m", 99, t0); err == nil {
		t.Fatal("20 missing candles are too many")
	}
}

func TestTagsAndTTL(t *testing.T) {
	e, err := NewEntry("", "SOL-USDT", []string{"big-move"}, "agent", "", false, time.Hour, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetTags([]string{" F-SOL-12 ", "", "F-SOL-12", "T-ARB-4"}); err != nil || len(e.Tags) != 2 || e.Tags[0] != "F-SOL-12" {
		t.Fatal(e.Tags, err)
	}
	for _, bad := range [][]string{{"a b"}, {"-x"}, {"a", "b", "c", "d", "e", "f"}} {
		if err := e.SetTags(bad); err == nil {
			t.Errorf("accepted tags %v", bad)
		}
	}
	for in, want := range map[string]time.Duration{"": 0, "0": 0, "7d": 7 * 24 * time.Hour, "12h": 12 * time.Hour, "90m": 90 * time.Minute} {
		if got, err := ParseTTL(in); err != nil || got != want {
			t.Errorf("%q: %v %v", in, got, err)
		}
	}
	for _, bad := range []string{"-1d", "1y", "d", "-2h"} {
		if _, err := ParseTTL(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
