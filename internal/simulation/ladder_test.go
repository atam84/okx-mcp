package simulation

import (
	"math"
	"testing"
	"time"
)

// path builds one-minute candles that move from one close to the next.
func path(closes ...float64) []LadderBar {
	bars := make([]LadderBar, len(closes))
	prev := closes[0]
	for i, c := range closes {
		bars[i] = LadderBar{OpenMS: int64(i) * 60000, Open: prev, High: math.Max(prev, c), Low: math.Min(prev, c), Close: c}
		prev = c
	}
	return bars
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestLadderModes(t *testing.T) {
	up := path(100, 102, 104, 106, 108, 110)
	swing := path(100, 103, 100, 97, 100, 103, 100, 97, 100)

	// Coins first: a rise sells tiers one step apart and keeps the core.
	r, err := RunLadder(LadderConfig{CorePct: 50, Tiers: 2, StepPct: 2}, up, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if r.WaitingBuys != 2 || !near(r.Coins, 0.5) || r.RoundTrips != 0 || r.ResultUSDT >= r.HoldResultUSDT {
		t.Fatalf("%+v", r)
	}
	if !near(r.ValueUSDT, r.Coins*110+r.USDT) {
		t.Fatalf("value %+v", r)
	}

	// USDT first: nothing to sell, buys wait under the start price.
	r, _ = RunLadder(LadderConfig{Tiers: 4, StepPct: 2, StartFrom: StartUSDT}, up, time.Minute)
	if r.Coins != 0 || !near(r.USDT, 100) || r.WaitingBuys != 4 || r.RoundTrips != 0 || !near(r.ResultUSDT, 0) {
		t.Fatalf("usdt start %+v", r)
	}
	r, _ = RunLadder(LadderConfig{Tiers: 4, StepPct: 2, StartFrom: StartUSDT}, swing, time.Minute)
	if r.RoundTrips == 0 || r.Coins < 0 || r.USDT < 0 {
		t.Fatalf("usdt start in a range %+v", r)
	}

	// Mixed: half the tiers start as coins.
	r, _ = RunLadder(LadderConfig{Tiers: 4, StepPct: 2, StartFrom: StartMixed}, path(100, 100.5), time.Minute)
	if !near(r.Coins, 0.5) || !near(r.USDT, 50) {
		t.Fatalf("mixed %+v", r)
	}

	// All the USDT back into coins grows the coins; the same quantity keeps
	// them and the gain is in USDT.
	all, _ := RunLadder(LadderConfig{Tiers: 1, StepPct: 3, MakerBps: 8, TakerBps: 10}, swing, time.Minute)
	same, _ := RunLadder(LadderConfig{Tiers: 1, StepPct: 3, Buyback: BuybackSameQ}, swing, time.Minute)
	if all.RoundTrips == 0 || all.RoundTrips != same.RoundTrips || all.CoinsChangePct <= 0 || all.KeptUSDT != 0 {
		t.Fatalf("all %+v", all)
	}
	if !near(same.CoinsChangePct, 0) || same.KeptUSDT <= 0 || same.AvgGainPerTrip <= 0 {
		t.Fatalf("same quantity %+v", same)
	}

	// A rally stop buys back at market once the price is far above the sale.
	stop, _ := RunLadder(LadderConfig{Tiers: 1, StepPct: 2, StopPct: 5}, path(100, 102, 105, 108), time.Minute)
	if stop.Stops != 1 || stop.WaitingBuys != 0 {
		t.Fatalf("stop %+v", stop)
	}

	for _, bad := range []LadderConfig{{StepPct: 0.05}, {StepPct: 2, Tiers: 51}, {StepPct: 2, CorePct: 99}, {StepPct: 2, StartFrom: "btc"},
		{StepPct: 2, Buyback: "half"}, {StepPct: 2, StopPct: -1}, {StepPct: 2, MakerBps: 500}} {
		if _, err := RunLadder(bad, swing, time.Minute); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if _, err := RunLadder(LadderConfig{StepPct: 2}, []LadderBar{{Open: 1, High: 1, Low: 2, Close: 1}, {Open: 1, High: 1, Low: 1, Close: 1}}, time.Minute); err == nil {
		t.Fatal("invalid candle accepted")
	}
}
