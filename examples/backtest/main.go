// Command backtest emits fictional JSON input for okx-mcp backtest.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"time"

	"okx-mcp/internal/simulation"
)

const day = int64(86400000)

type scenario struct {
	Initial    []simulation.Allocation `json:"initial"`
	Markets    []simulation.Market     `json:"markets"`
	SellAssets []string                `json:"sell_assets,omitempty"`
	Model      *simulation.ModelSplit  `json:"model,omitempty"`
	DCA        *simulation.DCA         `json:"dca,omitempty"`
	Plans      []simulation.Plan       `json:"plans"`
	Events     []simulation.Action     `json:"events"`
}

func main() {
	if len(os.Args) != 2 || (os.Args[1] != "model" && os.Args[1] != "dashboard") {
		fmt.Fprintln(os.Stderr, "usage: go run ./examples/backtest model|dashboard")
		os.Exit(2)
	}
	if err := json.NewEncoder(os.Stdout).Encode(generate(os.Args[1])); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func generate(name string) scenario {
	var s scenario
	s.Markets = []simulation.Market{{Asset: "SOL", TickSize: "0.1", LotSize: "0.001", MinSize: "0.01"}}
	if name == "model" {
		s.model()
	} else {
		s.dashboard()
	}
	return s
}

func (s *scenario) model() {
	s.Initial = []simulation.Allocation{{Asset: "SOL", Available: "60", PriceUSDT: "100"}, {Asset: "USDT", Available: "4000"}}
	s.SellAssets = []string{"SOL"}
	s.Model = &simulation.ModelSplit{CalibrationMS: 64 * day, TestMS: 96 * day}
	for i, d := range draws {
		t := int64(i) * day
		id := strconv.Itoa(i)
		regime, entry, exit := "uptrend", "ask", "bid"
		if i%2 != 0 {
			regime, entry, exit = "downtrend", "bid", "ask"
		}
		size, final := strconv.Itoa(d.size), strconv.Itoa(d.close)
		s.Plans = append(s.Plans, simulation.Plan{ID: "p" + id, AtMS: t, Asset: "SOL", Regime: regime, Quantity: size, Price: "100", LatencyMS: d.latency, FeeBps: "10"})
		s.Events = append(s.Events,
			simulation.Action{ID: "start" + id, AtMS: t, Kind: "mark", Asset: "SOL", Price: "100"},
			simulation.Action{ID: "q" + id, AtMS: t + d.delay, Kind: entry, Asset: "SOL", Price: "100", Quantity: size},
			simulation.Action{ID: "mark" + id, AtMS: t + 4000, Kind: "mark", Asset: "SOL", Price: final},
			simulation.Action{ID: "end" + id, AtMS: t + 4500, Kind: exit, Asset: "SOL", Price: final, Quantity: "5"})
	}
}

func (s *scenario) dashboard() {
	start := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC).UnixMilli()
	prices := []int{100, 101, 99, 102, 104, 103, 102, 105, 104, 107, 109, 107, 110, 111}
	s.Initial = []simulation.Allocation{{Asset: "SOL", PriceUSDT: "100", Protected: "15", Available: "5"}, {Asset: "USDT", Available: "8000"}}
	s.DCA = &simulation.DCA{Asset: "SOL", StartMS: start, IntervalMS: day, Count: len(prices), AmountUSDT: "100", FeeBps: "10"}
	for i, p := range prices {
		t := start + int64(i)*day
		id, price := strconv.Itoa(i), strconv.Itoa(p)
		closePrice := strconv.Itoa(p + 2)
		if i%3 == 0 {
			closePrice = strconv.Itoa(p - 1)
		}
		size := "4"
		if i == 12 {
			size = "8"
		}
		s.Plans = append(s.Plans, simulation.Plan{ID: fmt.Sprintf("C%02d", i+1), AtMS: t, Asset: "SOL", Regime: "uptrend", Quantity: size, Price: price, FeeBps: "10", LatencyMS: 50})
		s.Events = append(s.Events,
			simulation.Action{ID: "start" + id, AtMS: t, Kind: "mark", Asset: "SOL", Price: price},
			simulation.Action{ID: "ask" + id, AtMS: t + 60, Kind: "ask", Asset: "SOL", Price: price, Quantity: "4"},
			simulation.Action{ID: "move" + id, AtMS: t + 1200, Kind: "mark", Asset: "SOL", Price: closePrice},
			simulation.Action{ID: "bid" + id, AtMS: t + 1300, Kind: "bid", Asset: "SOL", Price: closePrice, Quantity: "4"})
		switch i {
		case 4:
			s.Events = append(s.Events, simulation.Action{ID: "flux", Kind: "feed_lost", AtMS: t + 5000}, simulation.Action{ID: "synchro", Kind: "resume", Note: "Flux de simulation rétabli", AtMS: t + 9000})
		case 8:
			s.Events = append(s.Events, simulation.Action{ID: "controle", Kind: "reconcile", Asset: "SOL", Quantity: "19", AtMS: t + 5000}, simulation.Action{ID: "audit", Kind: "reconcile", Asset: "SOL", Quantity: "20", AtMS: t + 6000}, simulation.Action{ID: "reprise", Kind: "resume", Note: "Quantité vérifiée", AtMS: t + 9000})
		}
	}
}

// Frozen draws from the original seed 197 keep the historical train/test
// split and outcomes reproducible across random number implementations.
// Latency and quote delay are in milliseconds.
var draws = [...]struct {
	size           int
	latency, delay int64
	close          int
}{
	{3, 25, 50, 101}, {3, 25, 50, 101}, {3, 75, 50, 99}, {3, 75, 200, 101},
	{3, 25, 200, 101}, {2, 75, 200, 101}, {2, 150, 100, 99}, {3, 25, 50, 99},
	{2, 75, 50, 99}, {2, 150, 100, 101}, {2, 75, 100, 99}, {3, 150, 50, 101},
	{2, 75, 200, 101}, {2, 75, 100, 99}, {3, 150, 50, 99}, {1, 150, 200, 99},
	{2, 25, 200, 99}, {2, 25, 50, 99}, {2, 150, 100, 99}, {3, 75, 50, 99},
	{2, 25, 200, 101}, {3, 75, 200, 99}, {3, 75, 50, 101}, {3, 25, 200, 101},
	{1, 25, 50, 99}, {3, 150, 50, 99}, {3, 150, 200, 101}, {2, 150, 50, 99},
	{1, 25, 200, 101}, {3, 150, 200, 99}, {2, 25, 100, 101}, {2, 75, 200, 99},
	{1, 25, 200, 99}, {3, 150, 200, 99}, {3, 75, 100, 101}, {3, 75, 200, 101},
	{3, 150, 200, 101}, {1, 25, 100, 99}, {1, 25, 50, 101}, {1, 75, 50, 99},
	{2, 75, 50, 99}, {3, 150, 50, 101}, {2, 25, 50, 99}, {3, 75, 50, 101},
	{1, 150, 50, 99}, {2, 25, 200, 99}, {2, 75, 50, 99}, {2, 150, 100, 99},
	{1, 150, 100, 99}, {1, 75, 50, 101}, {1, 25, 50, 99}, {3, 75, 100, 101},
	{3, 25, 50, 101}, {2, 75, 50, 101}, {2, 150, 200, 99}, {1, 150, 200, 101},
	{1, 25, 100, 99}, {2, 25, 50, 99}, {2, 150, 200, 101}, {1, 75, 200, 101},
	{3, 150, 50, 101}, {2, 150, 50, 99}, {3, 25, 50, 99}, {1, 150, 100, 99},
	{1, 25, 100, 101}, {1, 25, 200, 101}, {2, 75, 200, 101}, {2, 150, 200, 101},
	{2, 25, 100, 99}, {2, 150, 50, 101}, {3, 75, 200, 99}, {1, 75, 50, 99},
	{1, 25, 200, 101}, {2, 75, 100, 101}, {3, 75, 100, 99}, {2, 75, 100, 99},
	{3, 150, 100, 99}, {1, 75, 50, 99}, {1, 25, 50, 99}, {3, 150, 100, 101},
	{1, 75, 100, 101}, {1, 150, 200, 99}, {1, 25, 100, 101}, {1, 75, 200, 99},
	{3, 75, 100, 101}, {2, 150, 100, 101}, {1, 150, 200, 101}, {2, 75, 100, 99},
	{2, 150, 50, 101}, {2, 25, 50, 101}, {1, 75, 50, 101}, {3, 150, 100, 101},
	{1, 25, 100, 101}, {2, 75, 200, 101}, {2, 25, 200, 101}, {2, 75, 200, 101},
	{1, 150, 100, 101}, {2, 75, 100, 101}, {2, 75, 200, 101}, {1, 150, 200, 99},
	{2, 25, 100, 99}, {1, 25, 50, 101}, {2, 25, 200, 101}, {2, 25, 50, 101},
	{1, 25, 50, 101}, {3, 75, 50, 99}, {1, 25, 50, 99}, {3, 150, 100, 101},
	{1, 25, 100, 101}, {1, 150, 200, 99}, {1, 150, 50, 101}, {1, 75, 100, 99},
	{3, 75, 100, 99}, {1, 150, 50, 99}, {1, 75, 50, 99}, {3, 150, 200, 99},
	{3, 25, 50, 101}, {2, 75, 100, 99}, {2, 25, 100, 101}, {2, 25, 100, 99},
	{1, 75, 50, 101}, {1, 150, 200, 99}, {1, 75, 200, 101}, {2, 75, 50, 101},
	{1, 150, 100, 101}, {2, 75, 50, 101}, {2, 75, 200, 99}, {3, 150, 200, 99},
}
