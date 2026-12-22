package datastore

import (
	"math"
	"reflect"
	"strconv"
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

func wave(from int64, n int) []okx.Candle {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 6, 64) }
	out := make([]okx.Candle, n)
	for i := range out {
		at := from + int64(i)*3600000
		x := float64(at / 3600000)
		c := 100 + 5*math.Sin(x/9) + 2*math.Sin(x/2.3)
		out[i] = okx.Candle{OpenMS: at, Open: f(c), High: f(c + 1), Low: f(c - 1), Close: f(c), Volume: "1", QuoteVolume: f(100 + 50*math.Cos(x)), Confirmed: true}
	}
	return out
}

func TestIndicatorsFollowCandles(t *testing.T) {
	s := open(t, t.TempDir(), false)
	start := now.Add(-400 * time.Hour).UnixMilli()
	all := wave(start, 400)
	put := func(list []okx.Candle) {
		t.Helper()
		if _, _, err := s.PutCandles(ctx, "SOL-USDT", "1h", list, "test", now); err != nil {
			t.Fatal(err)
		}
	}
	update := func(want int) {
		t.Helper()
		if n, err := s.UpdateIndicators(ctx, "SOL-USDT", "1h", 0, now.UnixMilli()); err != nil || n != want {
			t.Fatalf("computed %d, want %d: %v", n, want, err)
		}
	}
	// A hole at candle 300: only the 51 candles before it have a full window.
	put(all[:300])
	put(all[301:])
	update(51)
	update(0)
	before, err := s.Indicators(ctx, "SOL-USDT", "1h", 0, now.UnixMilli())
	if err != nil || len(before) != 51 || before[0].OpenMS != all[249].OpenMS || before[50].Close == 0 {
		t.Fatal(len(before), err)
	}
	// Once filled, the others are computed, and the first ones did not move.
	put(all[300:301])
	unsaved, err := s.Indicators(ctx, "SOL-USDT", "1h", 0, now.UnixMilli())
	if err != nil || len(unsaved) != 151 {
		t.Fatal(len(unsaved), err)
	}
	update(100)
	stored, err := s.Indicators(ctx, "SOL-USDT", "1h", 0, now.UnixMilli())
	if err != nil || !reflect.DeepEqual(stored, unsaved) || !reflect.DeepEqual(stored[:51], before) {
		t.Fatal("stored values differ from computed ones", err)
	}
	if n, err := s.RebuildIndicators(ctx, "SOL-USDT", "1h"); err != nil || n != 151 {
		t.Fatal(n, err)
	}
	if again, _ := s.Indicators(ctx, "SOL-USDT", "1h", 0, now.UnixMilli()); !reflect.DeepEqual(again, stored) {
		t.Fatal("a rebuild changed the values")
	}
	// Values of other formulas are ignored, then replaced.
	if _, err := s.db.Exec("UPDATE indicators SET version=99, rsi_14=1 WHERE open_ms>=?", all[390].OpenMS); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.Indicators(ctx, "SOL-USDT", "1h", 0, now.UnixMilli()); !reflect.DeepEqual(again, stored) {
		t.Fatal("values of other formulas were read")
	}
	if c, err := s.IndicatorTotals(ctx); err != nil || c.Rows != 151 || c.Series != 1 || c.Outdated != 10 {
		t.Fatal(c, err)
	}
	update(10)
	// Pruning removes the candles and their indicators; the values whose
	// older candles left are still served and survive a rebuild.
	pruned, err := s.Prune(ctx, Retention{"1h": 100 * time.Hour}, now)
	if err != nil || pruned["1h"] != 300 || pruned["indicators"] != 51 {
		t.Fatal(pruned, err)
	}
	if n, err := s.RebuildIndicators(ctx, "SOL-USDT", "1h"); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if left, err := s.Indicators(ctx, "SOL-USDT", "1h", 0, now.UnixMilli()); err != nil || !reflect.DeepEqual(left, stored[51:]) {
		t.Fatal(len(left), err)
	}
	if _, err := s.UpdateIndicators(ctx, "SOL-USDT", "1m", 0, 1); err == nil {
		t.Fatal("1m has no indicators")
	}
	if bars, err := s.ClosedBars(ctx, "SOL-USDT", "1h", all[300].OpenMS, now.UnixMilli()); err != nil || len(bars) != 100 {
		t.Fatal(len(bars), err)
	}
	if bars, _ := s.ClosedBars(ctx, "SOL-USDT", "1h", all[299].OpenMS, now.UnixMilli()); bars != nil {
		t.Fatal("a missing candle must give nothing")
	}
}
