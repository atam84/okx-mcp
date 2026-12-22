package main

import (
	"errors"
	"testing"

	"github.com/atam84/okx-mcp/sdk/go"
)

func intp(n int) *int { return &n }

// Reference values from the okx-trading plan.py rules (cap 5 USDT, 30 bps).
func TestMatchesReferencePlans(t *testing.T) {
	out, err := analyze(input{Kind: "entry", Instrument: "SOL-USDT", Price: "125.40", Size: "1.5", LotSize: "0.0001", TickSize: "0.01", Invalidation: "121.00", Reason: "G entry"})
	if err != nil || out.Status != "SIZE_REDUCED" || out.Size != "1.0426" || out.EstimatedLoss != "4.98" || out.ValueUSDT != "130.75" ||
		*out.Plan != (plan{Reason: "G entry", MaxSize: "1.0426", Invalidation: "121", CostBps: 30, Budget: "4.99"}) {
		t.Fatal(out, err)
	}
	out, err = analyze(input{Kind: "exit_buy", Price: "100", Size: "0.2", LotSize: "0.0001", TickSize: "0.01", Reason: "T buy-back"})
	if err != nil || out.Status != "OK" || out.Plan.Invalidation != "85" || out.Plan.Budget != "3.07" || out.Side != "buy" {
		t.Fatal(out, err)
	}
	// A short linear swap entry: 3 contracts of 0.01 ETH, stop above.
	out, err = analyze(input{Kind: "entry", Side: "sell", Price: "2000", Size: "3", LotSize: "1", TickSize: "0.01", Contract: "0.01", Invalidation: "2050", Reason: "short"})
	if err != nil || out.Status != "OK" || out.Plan.Budget != "1.69" || out.EstimatedLoss != "1.68" || out.ValueUSDT != "60" {
		t.Fatal(out, err)
	}
}

// The plan passes the server's check: loss at the worse stop price stays
// within budget_usdt, which stays within the cap.
func TestStopLimitAndCap(t *testing.T) {
	base := input{Kind: "entry", Price: "100", Size: "1", LotSize: "0.01", TickSize: "0.1", Invalidation: "98", Reason: "r", CostBps: intp(20)}
	out, err := analyze(base)
	if err != nil || out.Plan.Budget != "2.21" { // 1 x (2 + 0.2) = 2.20
		t.Fatal(out, err)
	}
	base.StopOrder = "97.5"
	if out, err = analyze(base); err != nil || out.EstimatedLoss != "2.7" || out.Plan.Invalidation != "98" || out.Plan.Budget != "2.71" {
		t.Fatal(out, err)
	}
	base.MaxRisk, base.MinSize = "1", "0.5"
	if out, err = analyze(base); err != nil || out.Status != "NO_PLAN" || out.Plan != nil || out.Reasons[0] != "reduced_size_below_minimum" {
		t.Fatal(out, err)
	}
	base.MaxRisk = "0.02"
	if out, err = analyze(base); err != nil || out.Status != "NO_PLAN" || out.Reasons[0] != "one_lot_exceeds_cap" {
		t.Fatal(out, err)
	}
	// A buy-back above the cap is never reduced: no plan.
	exit := input{Kind: "exit_buy", Price: "100", Size: "1", LotSize: "1", TickSize: "1", Reason: "r"}
	if out, err = analyze(exit); err != nil || out.Status != "NO_PLAN" || out.Reasons[0] != "budget_above_cap" || out.Size != "1" {
		t.Fatal(out, err)
	}
}

func TestFieldErrors(t *testing.T) {
	ok := input{Kind: "entry", Price: "100", Size: "1", LotSize: "0.01", TickSize: "0.1", Invalidation: "98", Reason: "r"}
	for field, change := range map[string]func(*input){
		"kind":                  func(i *input) { i.Kind = "close" },
		"side":                  func(i *input) { i.Side = "long" },
		"reason":                func(i *input) { i.Reason = " " },
		"price":                 func(i *input) { i.Price = "1e2" },
		"size":                  func(i *input) { i.Size = "1.005" },
		"invalidation_price":    func(i *input) { i.Invalidation = "101" },
		"tick_size":             func(i *input) { i.TickSize = "" },
		"cost_bps":              func(i *input) { i.CostBps = intp(0) },
		"exit_buy_distance_pct": func(i *input) { i.Kind, i.Invalidation, i.DistancePct = "exit_buy", "", "100" },
		"stop_order_price":      func(i *input) { i.StopOrder = "-1" },
	} {
		in := ok
		change(&in)
		var fe plugin.FieldError
		if _, err := analyze(in); !errors.As(err, &fe) || fe.Field != field || !fe.Valid() {
			t.Error(field, err)
		}
	}
	in := ok
	in.Kind, in.Side = "exit_buy", "sell"
	if _, err := analyze(in); err == nil {
		t.Fatal("sell exit_buy accepted")
	}
}
