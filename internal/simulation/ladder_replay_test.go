package simulation

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestLadderReplayTierGrid compares RunLadder with okx-trading's tier_grid.py
// on the 5-minute candles of its 18 December study. LADDER_REPLAY names a
// directory with rows/<COIN>.json ([ts, o, h, l, c]) and py.jsonl, the
// reference results; without it the test is skipped.
func TestLadderReplayTierGrid(t *testing.T) {
	dir := os.Getenv("LADDER_REPLAY")
	if dir == "" {
		t.Skip("LADDER_REPLAY not set")
	}
	f, err := os.Open(filepath.Join(dir, "py.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	bars := map[string][]LadderBar{}
	load := func(coin string) []LadderBar {
		if b, ok := bars[coin]; ok {
			return b
		}
		raw, err := os.ReadFile(filepath.Join(dir, "rows", coin+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var rows [][5]float64
		if err := json.Unmarshal(raw, &rows); err != nil {
			t.Fatal(err)
		}
		out := make([]LadderBar, len(rows))
		for i, r := range rows {
			out[i] = LadderBar{OpenMS: int64(r[0]), Open: r[1], High: r[2], Low: r[3], Close: r[4]}
		}
		bars[coin] = out
		return out
	}
	var worst float64
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var want struct {
			Coin                     string
			Core, G, Stop            float64
			Part                     string
			A, B                     int
			Result, Hold, Avg, Coins float64
			PerDay                   float64 `json:"per_day"`
			Trips, Stops             int
		}
		if err := json.Unmarshal(sc.Bytes(), &want); err != nil {
			t.Fatal(err)
		}
		cfg := LadderConfig{CorePct: want.Core * 100, Tiers: 4, StepPct: want.G, StopPct: want.Stop, MakerBps: 8, TakerBps: 10}
		got, err := RunLadder(cfg, load(want.Coin)[want.A:want.B], 5*time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		for i, d := range []float64{got.ResultUSDT - want.Result, got.HoldResultUSDT - want.Hold, got.TripsPerDay - want.PerDay,
			got.AvgGainPerTrip - want.Avg, got.CoinsChangePct/100 - want.Coins} {
			if math.Abs(d) > 1e-9 {
				t.Errorf("%s core %v g %v stop %v %s: field %d differs by %g", want.Coin, want.Core, want.G, want.Stop, want.Part, i, d)
			}
			worst = math.Max(worst, math.Abs(d))
		}
		if got.RoundTrips != want.Trips || got.Stops != want.Stops || math.Abs(got.ResultUSDT-want.Result) > 1e-9 {
			t.Errorf("%s core %v g %v stop %v %s: go %+v, want %+v", want.Coin, want.Core, want.G, want.Stop, want.Part, got, want)
		}
		n++
	}
	t.Logf("%d runs, largest difference %.3g", n, worst)
}
