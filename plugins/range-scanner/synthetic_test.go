package main

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/atam84/okx-mcp/sdk/go"
)

var scanStart = time.Date(2026, 10, 22, 17, 0, 0, 0, time.UTC)

// synthetic builds hourly candles from integer ticks of 0.0001 with a linear
// congruential generator, so that Python reproduces them exactly. The price
// swings by up to amp ticks an hour around a target that moves by drift
// ticks an hour.
func synthetic(seed uint32, hours int, start, amp, drift int64) []plugin.Bar {
	x := seed
	next := func(mod int64) int64 {
		x = x*1664525 + 1013904223
		return int64(x>>8) % mod
	}
	price := start
	out := make([]plugin.Bar, 0, hours)
	for i := range hours {
		open := price
		target := start + drift*int64(i)
		close := max(open+next(2*amp+1)-amp+(target-open)/30, 50)
		high := max(open, close) + next(amp)
		low := max(min(open, close)-next(amp), 10)
		vol := next(50000) * 37
		f := func(v int64) float64 { return float64(v) / 10000 }
		out = append(out, plugin.Bar{OpenMS: scanStart.Add(time.Duration(i) * time.Hour).UnixMilli(), Open: f(open), High: f(high), Low: f(low), Close: f(close), VolumeUSDT: float64(vol) / 100})
		price = close
	}
	return out
}

var series = map[string]func() []plugin.Bar{
	"FLAT-USDT":  func() []plugin.Bar { return synthetic(7, 1440, 25000, 600, 0) },
	"DOWN-USDT":  func() []plugin.Bar { return synthetic(11, 1440, 40000, 700, -17) },
	"UP-USDT":    func() []plugin.Bar { return synthetic(3, 1500, 9000, 150, 4) },
	"SHORT-USDT": func() []plugin.Bar { return synthetic(5, 700, 1500, 30, 0) },
}

// RANGE_SCANNER_DUMP=FILE writes the candles for the Python reference.
func TestDumpSynthetic(t *testing.T) {
	path := os.Getenv("RANGE_SCANNER_DUMP")
	if path == "" {
		t.Skip("set RANGE_SCANNER_DUMP to write the synthetic candles")
	}
	out := map[string][][6]any{}
	for id, gen := range series {
		for _, b := range gen() {
			out[id] = append(out[id], [6]any{b.OpenMS, b.Open, b.High, b.Low, b.Close, b.VolumeUSDT})
		}
	}
	raw, _ := json.Marshal(out)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}
