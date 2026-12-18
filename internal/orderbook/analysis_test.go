package orderbook

import (
	"strconv"
	"testing"
	"time"
)

func sampleBook() View {
	return View{
		Instrument: pair, Sequence: 77, ObservedAt: time.Unix(1700000000, 0).UTC(),
		Asks: []Level{{"101", "1"}, {"104", "3"}},
		Bids: []Level{{"99", "2"}, {"96", "1"}},
	}
}

func analyze(t *testing.T, v View, usdt, quantity, band string) Analysis {
	t.Helper()
	a, err := NewAnalyzer(usdt, quantity, band)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Observe(v); err != nil {
		t.Fatal(err)
	}
	out, err := a.Result()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAnalysisBaseAndInclusiveBand(t *testing.T) {
	// The two top prices are exactly 100 bps away from the midpoint.
	r := analyze(t, sampleBook(), "", "3", "100")
	if r.Midpoint != "100" || r.SizeUnit != "base" || r.Spread.CurrentBps != "200" || r.Spread.P95Bps != nil || r.Buy.DepthUSDT != "101" || r.Sell.DepthUSDT != "198" {
		t.Fatalf("wrong band or spread: %+v", r)
	}
	// 1*101 + 2*104 = 309. The last ask is only partially consumed.
	if !r.Buy.Complete || r.Buy.LevelsUsed != 2 || r.Buy.FilledQuantity != "3" || r.Buy.FilledUSDT != "309" || r.Buy.AveragePrice != "103" || r.Buy.WorstPrice != "104" || r.Buy.SlippageBps != "198.019801980198" {
		t.Fatalf("buy %+v", r.Buy)
	}
	// 2*99 + 1*96 = 294. An exact last fill is still complete.
	if !r.Sell.Complete || r.Sell.UnfilledSize != "0" || r.Sell.LevelsUsed != 2 || r.Sell.FilledUSDT != "294" || r.Sell.AveragePrice != "98" || r.Sell.SlippageBps != "101.010101010101" {
		t.Fatalf("sell %+v", r.Sell)
	}
}

func TestAnalysisGrossQuoteAndShortfall(t *testing.T) {
	r := analyze(t, sampleBook(), "309", "", "")
	if r.SizeUnit != "usdt" || r.BandBps != "5" || r.Buy.DepthUSDT != "0" || r.Sell.DepthUSDT != "0" || r.Buy.VisibleUSDT != "413" || r.Sell.VisibleUSDT != "294" {
		t.Fatalf("depth %+v", r)
	}
	if !r.Buy.Complete || r.Buy.FilledUSDT != "309" || r.Buy.FilledQuantity != "3" || r.Buy.AveragePrice != "103" {
		t.Fatalf("buy %+v", r.Buy)
	}
	if r.Sell.Complete || r.Sell.UnfilledSize != "15" || r.Sell.FilledQuantity != "3" || r.Sell.FilledUSDT != "294" || r.Sell.AveragePrice != "98" {
		t.Fatalf("sell %+v", r.Sell)
	}
	r = analyze(t, sampleBook(), "246", "", "400")
	if r.Sell.FilledQuantity != "2.5" || r.Sell.FilledUSDT != "246" || r.Sell.AveragePrice != "98.4" || r.Sell.DepthUSDT != "294" || r.Buy.DepthUSDT != "413" {
		t.Fatalf("partial last bid: %+v", r)
	}
	r = analyze(t, sampleBook(), "", "5", "")
	if r.Buy.Complete || r.Sell.Complete || r.Buy.UnfilledSize != "1" || r.Sell.UnfilledSize != "2" || r.Buy.AveragePrice != "103.25" {
		t.Fatalf("base shortfall %+v", r)
	}
}

func TestAnalysisExactFractionsAndSingleLevel(t *testing.T) {
	v := sampleBook()
	v.Asks = []Level{{"0.3", "0.1"}, {"0.31", "1"}}
	v.Bids = []Level{{"0.29", "2"}}
	r := analyze(t, v, "0.03", "", "")
	if r.Buy.LevelsUsed != 1 || !r.Buy.Complete || r.Buy.FilledQuantity != "0.1" || r.Buy.SlippageBps != "0" || r.Sell.SlippageBps != "0" {
		t.Fatalf("exact boundary %+v", r)
	}
	r = analyze(t, v, "0.03000000000000000001", "", "")
	if r.Buy.LevelsUsed != 2 || r.Buy.FilledUSDT != "0.03000000000000000001" {
		t.Fatalf("rounded before matching: %+v", r.Buy)
	}
}

func TestAnalysisFlagsLimitedDepth(t *testing.T) {
	v := sampleBook()
	v.Asks = nil
	v.Bids = nil
	for i := 1; i <= MaxDepth; i++ {
		v.Asks = append(v.Asks, Level{strconv.Itoa(1000000 + i), "1"})
		v.Bids = append(v.Bids, Level{strconv.Itoa(1000000 - i), "1"})
	}
	r := analyze(t, v, "500", "", "")
	if !r.Buy.BandTruncated || !r.Sell.BandTruncated || r.Buy.LevelsUsed != 1 || r.Buy.DepthUSDT != r.Buy.VisibleUSDT {
		t.Fatalf("band limit %+v", r)
	}
	r = analyze(t, v, "500", "", "4")
	if r.Buy.BandTruncated || r.Sell.BandTruncated {
		t.Fatalf("edge reached: %+v", r)
	}
}

func TestSpreadSamplesAndResynchronization(t *testing.T) {
	a, err := NewAnalyzer("500", "", "")
	if err != nil {
		t.Fatal(err)
	}
	v := sampleBook()
	start := v.ObservedAt
	observe := func(second, half int) {
		t.Helper()
		v.ObservedAt = start.Add(time.Duration(second) * time.Second)
		v.Asks[0].Price = strconv.Itoa(10000 + half)
		v.Bids[0].Price = strconv.Itoa(10000 - half)
		if err := a.Observe(v); err != nil {
			t.Fatal(err)
		}
		v.Updates++
	}
	// First event in second zero must not overweight that second.
	observe(0, 4)
	for i := 0; i < 1709; i++ {
		observe(i, 1)
	}
	observe(1709, 2)
	for i := 1710; i < 1800; i++ {
		observe(i, 3)
	}
	if stats := a.spreadStats(); stats.P95Bps != nil || stats.SampledSeconds != 1799 {
		t.Fatalf("used incomplete second: %+v", stats)
	}
	observe(1800, 3)
	stats := a.spreadStats()
	if stats.P95Bps == nil || *stats.P95Bps != "4" || stats.MinBps != "2" || stats.MaxBps != "8" || stats.CurrentBps != "6" || stats.Observations != 1802 {
		t.Fatalf("nearest rank: %+v", stats)
	}
	observe(1801, 3)
	if stats := a.spreadStats(); stats.P95Bps == nil || *stats.P95Bps != "6" {
		t.Fatalf("expired sample: %+v", stats)
	}
	observe(1803, 1)
	if stats := a.spreadStats(); stats.P95Bps != nil || stats.SampledSeconds != 1799 {
		t.Fatalf("missing second filled: %+v", stats)
	}
	v.Updates = 0
	v.Resyncs++
	observe(1804, 5)
	if stats := a.spreadStats(); stats.P95Bps != nil || stats.Observations != 1 || stats.SampledSeconds != 0 || stats.MinBps != "10" || stats.MaxBps != "10" {
		t.Fatalf("stale statistics after reset: %+v", stats)
	}
}

func TestAnalysisInvalidInput(t *testing.T) {
	for _, args := range [][3]string{{"", "", ""}, {"1", "1", ""}, {"0", "", ""}, {"", "-2", ""}, {"NaN", "", ""}, {"", "1/2", ""}, {"1e8", "", ""}, {"1", "", "0"}, {"1", "", "10000"}} {
		if _, err := NewAnalyzer(args[0], args[1], args[2]); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	a, err := NewAnalyzer("10", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Result(); err == nil {
		t.Fatal("analyzed without a book")
	}
	if err := a.Observe(View{}); err == nil {
		t.Fatal("accepted empty view")
	}
}
