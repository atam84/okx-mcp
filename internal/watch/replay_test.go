package watch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/news"
)

// replayConfig is the synthetic state the replay shares with watch.py.
type replayConfig struct {
	Start  int64             `json:"start_ms"`
	End    int64             `json:"end_ms"`
	Step   int64             `json:"step_ms"`
	Coins  map[string]string `json:"coins"`
	FPairs []string          `json:"f_pairs"`
	Levels map[string]float64
	Regime string `json:"regime_seed"`
	Orders []struct {
		ID         string  `json:"order_id"`
		Label      string  `json:"label"`
		Instrument string  `json:"instrument"`
		Side       string  `json:"side"`
		Price      float64 `json:"price"`
	}
}

// replaySource reads closed candles from a store filled by data backfill.
type replaySource struct {
	store  *datastore.Store
	orders []datastore.JournalOrder
}

func (r replaySource) Window(ctx context.Context, inst, frame string, count int, asOf time.Time) ([]Bar, error) {
	step := bars.Steps[frame].Milliseconds()
	end := bars.LastClose(asOf, frame).UnixMilli()
	got, err := r.store.Candles(ctx, inst, frame, end-int64(count)*step, end)
	if err != nil {
		return nil, err
	}
	var out []Bar
	for at := end - int64(count)*step; at < end; at += step {
		c, ok := got[at]
		if !ok {
			continue
		}
		f := func(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }
		out = append(out, Bar{OpenMS: at, Open: f(c.Open), High: f(c.High), Low: f(c.Low), Close: f(c.Close), VolumeQuote: f(c.QuoteVolume)})
	}
	return out, nil
}

// Last is the close of the last 5-minute candle: the passes run 5 s after
// it closed, as the watch.py replay assumes.
func (r replaySource) Last(ctx context.Context, insts []string) (map[string]float64, error) {
	return nil, nil
}

func (r replaySource) Orders(context.Context) ([]datastore.JournalOrder, error) { return r.orders, nil }

func (r replaySource) News(context.Context, []string, int64, int64) (map[string][]news.Item, error) {
	return nil, nil
}

// TestReplayWatchPy runs the passes of a replayed day and writes the
// events for comparison with watch.py. WATCH_REPLAY names the directory
// that holds config.json and the backfilled data store.
func TestReplayWatchPy(t *testing.T) {
	dir := os.Getenv("WATCH_REPLAY")
	if dir == "" {
		t.Skip("set WATCH_REPLAY to replay watch.py")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg replayConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	data, err := datastore.Open(ctx, filepath.Join(dir, "data"), false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	st := openStore(t)
	src := replaySource{store: data}
	for _, o := range cfg.Orders {
		src.orders = append(src.orders, datastore.JournalOrder{Kind: "order", OrderID: o.ID, Instrument: o.Instrument, Side: o.Side,
			Price: strconv.FormatFloat(o.Price, 'f', -1, 64), Tag: o.Label, State: "live"})
	}
	start := time.UnixMilli(cfg.Start)
	f := map[string]bool{}
	for _, c := range cfg.FPairs {
		f[c] = true
	}
	for coin, role := range cfg.Coins {
		specs := []string{"big-move", "rsi", "volume-spike", "order-touch"}
		if role == "swing" || role == "tiers" {
			specs[1] = "rsi@info"
		}
		if lvl, ok := cfg.Levels[coin]; ok {
			specs = append(specs, fmt.Sprintf("daily-close-level:%s:below:1d_okx", strconv.FormatFloat(lvl, 'f', -1, 64)))
		}
		if coin == "BTC" {
			specs = append(specs, "regime:50:1d_okx")
		}
		add(t, st, "", coin+"-USDT", specs, f[coin] || coin == "OP", 0, start)
	}
	if err := st.SetWatchState(ctx, map[string]string{"entry:BTC-USDT:regime:50:1d_okx:BTC-USDT": cfg.Regime}, start); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(filepath.Join(dir, "go.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	enc := json.NewEncoder(out)
	var slowest time.Duration
	passes := 0
	for now := cfg.Start; now <= cfg.End; now += cfg.Step {
		began := time.Now()
		r, err := Run(ctx, st, src, time.UnixMilli(now))
		if err != nil {
			t.Fatal(err)
		}
		slowest = max(slowest, time.Since(began))
		passes++
		if len(r.Errors) > 0 {
			t.Errorf("%d: %s", now, strings.Join(r.Errors, "; "))
		}
		for _, e := range r.Events {
			_ = enc.Encode(map[string]any{"t": now, "severity": e.Severity, "kind": e.Kind, "instrument": e.Instrument, "message": e.Message})
		}
	}
	t.Logf("%d passes, slowest %v", passes, slowest)
}
