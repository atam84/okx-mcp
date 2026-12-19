package mcpserver

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"okx-mcp/internal/simulation"
)

func TestSimulatedPortfolioIsIsolated(t *testing.T) {
	const tool = "simulate_spot_portfolio"
	for _, trading := range []bool{false, true} {
		ex := newFake()
		cs := connect(t, ex, Options{Trading: trading, CredentialsErr: errors.New("no credentials")})
		start := []map[string]string{{"asset": "SOL", "protected": "15", "available": "5", "price_usdt": "99"}}
		sale := map[string]string{"kind": "sell", "asset": "SOL", "amount": "5", "received": "499.5", "cycle_id": "s1"}
		closeSale := map[string]string{"kind": "close", "asset": "SOL", "amount": "499.5", "received": "5.04040909", "cycle_id": "s1"}
		args := map[string]any{"initial": start, "events": []map[string]string{sale, closeSale}}
		r, msg := call[simulation.Report](t, cs, tool, args)
		if msg != "" || r.ManagedUSDT != "1984.00049991" || r.PassiveUSDT != "1980" || r.DifferenceUSDT != "4.00049991" ||
			len(r.ClosedCycles) != 1 || r.ClosedCycles[0].Net != "0.04040909" || r.Balances[0].Gains != "0.04040909" {
			t.Fatalf("%+v %s", r, msg)
		}
		again, msg := call[simulation.Report](t, cs, tool, args)
		if msg != "" || !reflect.DeepEqual(again, r) {
			t.Fatalf("replay changed: %+v %s", again, msg)
		}
		args["events"] = []map[string]string{sale, sale}
		if _, msg := call[simulation.Report](t, cs, tool, args); !strings.Contains(msg, "events[1]") {
			t.Fatalf("repeated cycle accepted: %s", msg)
		}
		delete(args, "events")
		empty, msg := call[simulation.Report](t, cs, tool, args)
		if msg != "" || empty.ManagedUSDT != "1980" || len(empty.OpenCycles)+len(empty.ClosedCycles) != 0 || len(ex.calls) != 0 || ex.writes() != 0 {
			t.Fatalf("unexpected side effect: %+v %s %v", empty, msg, ex.calls)
		}
	}
}

func TestSimulateSpotOrdersOffline(t *testing.T) {
	initial := []simulation.Allocation{{Asset: "SOL", PriceUSDT: "100", Available: "2"}}
	markets := []simulation.Market{{Asset: "SOL", TickSize: "0.1", LotSize: "0.01", MinSize: "0.01"}}
	events := []simulation.Action{
		{ID: "entry", Kind: "sell", Asset: "SOL", Quantity: "2", Price: "100", TTLMS: 10},
		{ID: "fill", Kind: "bid", Asset: "SOL", Quantity: "1", Price: "100", AtMS: 1},
	}
	for _, trading := range []bool{false, true} {
		ex := newFake()
		cs := connect(t, ex, Options{Trading: trading, CredentialsErr: errors.New("offline")})
		args := map[string]any{"initial": initial, "markets": markets, "events": events}
		r, msg := call[simulation.BrokerReport](t, cs, "simulate_spot_orders", args)
		if msg != "" || len(r.Fills) != 1 || r.Orders[0].Status != "partial" || r.Portfolio.Balances[1].Reserved != "100" || len(ex.calls) != 0 {
			t.Fatalf("%+v %s %v", r, msg, ex.calls)
		}
	}
}

func TestRiskControlsMCP(t *testing.T) {
	for _, trading := range []bool{true, false} {
		ex := newFake()
		cs := connect(t, ex, Options{Trading: trading, CredentialsErr: errors.New("offline")})
		args := map[string]any{
			"initial": []simulation.Allocation{{Asset: "SOL", PriceUSDT: "100", Available: "20"}},
			"markets": []simulation.Market{{Asset: "SOL", TickSize: "0.1", LotSize: "0.01", MinSize: "0.01"}},
			"risk":    map[string]any{},
			"events": []simulation.Action{
				{ID: "halt", AtMS: 1, Kind: "halt"},
				{ID: "sale", AtMS: 2, Kind: "sell", Asset: "SOL", Price: "100", Quantity: "1", TTLMS: 10},
			},
		}
		out, msg := call[simulation.BrokerReport](t, cs, "simulate_spot_orders", args)
		if msg != "" || out.Risk == nil || len(out.Risk.Log) != 2 || out.Risk.Log[1].Reason != "halt" || len(out.Orders) > 0 || len(ex.calls) > 0 {
			t.Fatalf("risk gate: %+v %s %v", out, msg, ex.calls)
		}
	}
}

func TestBacktestSpotOffline(t *testing.T) {
	ex := newFake()
	cs := connect(t, ex, Options{CredentialsErr: errors.New("offline")})
	args := map[string]any{
		"initial": []simulation.Allocation{{Asset: "SOL", PriceUSDT: "100"}, {Asset: "USDT", Available: "10000"}},
		"markets": []simulation.Market{{Asset: "SOL", TickSize: "0.1", LotSize: "0.1", MinSize: "0.1"}},
		"plans":   []simulation.Plan{{ID: "a", Asset: "SOL", Regime: "uptrend", Quantity: "1", Price: "100"}},
		"events":  []simulation.Action{{ID: "t", Kind: "tick", AtMS: 4000}},
	}
	r, msg := call[simulation.BacktestReport](t, cs, "backtest_spot", args)
	if msg != "" || r.Summary.Unfilled != 1 || len(ex.calls) != 0 {
		t.Fatalf("%s %+v", msg, r)
	}
}
