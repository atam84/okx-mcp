package simulation

import (
	"reflect"
	"strings"
	"testing"
)

func sampleBatch(events ...Action) Batch {
	return Batch{
		Initial: []Allocation{{Asset: "SOL", PriceUSDT: "100", Protected: "60", Available: "20"}, {Asset: "USDT", Available: "2000"}, {Asset: "FEE", Available: "1", PriceUSDT: "2"}},
		Markets: []Market{{Asset: "SOL", TickSize: "0.1", LotSize: "0.01", MinSize: "0.02", MaxSize: "30"}},
		Events:  events,
	}
}

func runBatch(t *testing.T, in Batch) BrokerReport {
	t.Helper()
	out, err := ReplayOrders(in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPartialEntryAndExit(t *testing.T) {
	in := sampleBatch(
		Action{Kind: "buy", ID: "b", AtMS: 1, Asset: "SOL", Quantity: "5.009", Price: "100.09", FeeBps: "10", LatencyMS: 50, TTLMS: 100},
		Action{Kind: "ask", ID: "early", AtMS: 50, Asset: "SOL", Quantity: "5", Price: "99"},
	)
	r := runBatch(t, in)
	if len(r.Fills) != 0 || r.Orders[0].Status != "pending" || r.Orders[0].Limit != "100" || r.Orders[0].Quantity != "5" || r.Portfolio.Balances[1].Reserved != "500" || r.Portfolio.ManagedUSDT != "10002" {
		t.Fatalf("premature fill or reservation %+v", r)
	}
	in.Events = append(in.Events, Action{Kind: "ask", ID: "a", AtMS: 51, Asset: "SOL", Price: "99", Quantity: "2.009"})
	r = runBatch(t, in)
	if len(r.Fills) != 1 || r.Orders[0].Status != "partial" || r.Orders[0].Remaining != "3" || r.Fills[0].Fee != "0.002" ||
		r.Portfolio.Balances[0].Reserved != "1.998" || r.Portfolio.Balances[1].Reserved != "300" || r.Portfolio.Balances[1].Available != "1502" {
		t.Fatalf("entry %+v", r)
	}
	in.Events = append(in.Events,
		Action{Kind: "ask", ID: "late", AtMS: 101, Asset: "SOL", Price: "98", Quantity: "3"},
		Action{Kind: "close", ID: "x", OrderID: "b", AtMS: 102, Price: "100.01", TTLMS: 50, FeeBps: "10"},
		Action{Kind: "bid", ID: "below", AtMS: 103, Asset: "SOL", Price: "100", Quantity: "2"},
		Action{Kind: "bid", ID: "sale", AtMS: 104, Asset: "SOL", Price: "101", Quantity: "1"},
		Action{Kind: "tick", ID: "timeout", AtMS: 152},
	)
	r = runBatch(t, in)
	if len(r.Fills) != 2 || r.Orders[0].Status != "expired" || r.Orders[1].Status != "expired" || r.Orders[1].Limit != "100.1" ||
		r.Orders[1].Quantity != "1.99" || r.Orders[1].Remaining != "0.99" || r.Portfolio.Balances[1].Available != "1802" ||
		r.Portfolio.OpenCycles[0].Recovered != "100.899" || r.Portfolio.Balances[1].Reserved != "100.899" || r.Portfolio.Balances[0].Reserved != "0.998" {
		t.Fatalf("partial exit %+v", r)
	}
	in.Events = append(in.Events,
		Action{Kind: "close", ID: "retry", OrderID: "b", AtMS: 155, Price: "101", TTLMS: 50},
		Action{Kind: "bid", ID: "done", AtMS: 160, Asset: "SOL", Price: "101", Quantity: "2"},
	)
	r = runBatch(t, in)
	if len(r.Portfolio.OpenCycles) != 0 || r.Portfolio.Balances[0].Residual != "0.008" || r.Portfolio.Balances[1].Gains != "2.889" ||
		r.Portfolio.Balances[1].Available != "2000" || r.Portfolio.DifferenceUSDT != "3.689" || r.Orders[2].Status != "filled" {
		t.Fatalf("settlement %+v", r)
	}
}

func TestRepurchaseAndThirdToken(t *testing.T) {
	r := runBatch(t, sampleBatch(
		Action{ID: "s", Kind: "sell", Asset: "SOL", Quantity: "5", Price: "99.91", TTLMS: 30, FeeBps: "10", FeeAsset: "FEE"},
		Action{ID: "bid", AtMS: 1, Kind: "bid", Asset: "SOL", Quantity: "5", Price: "100"},
		Action{ID: "buyback", AtMS: 2, Kind: "close", OrderID: "s", Price: "110.09", TTLMS: 30, FeeBps: "10"},
		Action{ID: "ask", AtMS: 3, Kind: "ask", Asset: "SOL", Quantity: "5", Price: "109"},
	))
	if r.Portfolio.Balances[2].Available != "0.75" || r.Fills[0].Fee != "0.25" || r.Fills[1].FeeAsset != "SOL" ||
		r.Orders[1].Quantity != "4.54" || r.Portfolio.Balances[1].Residual != "5.14" || r.Portfolio.Balances[1].Available != "2000" ||
		r.Portfolio.Balances[0].Available != "19.53546" || r.Portfolio.ClosedCycles[0].Net != "-0.46454" || r.Portfolio.DifferenceUSDT != "-41.814" {
		t.Fatalf("%+v", r)
	}
}

func TestPriceTimeAndCancellation(t *testing.T) {
	in := sampleBatch(
		Action{ID: "a", Kind: "buy", Asset: "SOL", Quantity: "1", Price: "100", TTLMS: 10},
		Action{ID: "b", Kind: "buy", Asset: "SOL", Quantity: "1", Price: "101", TTLMS: 10},
		Action{ID: "c", Kind: "buy", Asset: "SOL", Quantity: "1", Price: "101", TTLMS: 10},
		Action{Kind: "ask", ID: "q", Asset: "SOL", Quantity: "1.5", Price: "99", AtMS: 1},
		Action{Kind: "cancel", ID: "stop", OrderID: "c", AtMS: 2},
		Action{Kind: "tick", ID: "time", AtMS: 10},
	)
	r := runBatch(t, in)
	if len(r.Fills) != 2 || r.Fills[0].OrderID != "b" || r.Fills[1].OrderID != "c" || r.Fills[1].Quantity != "0.5" ||
		r.Orders[2].Status != "cancelled" || r.Orders[0].Status != "expired" || r.Portfolio.Balances[1].Available != "1851.5" || r.Portfolio.Balances[1].Reserved != "0" {
		t.Fatalf("price-time priority %+v", r)
	}
	in.Events = append(in.Events, in.Events...)
	if got := runBatch(t, in); !reflect.DeepEqual(got, r) {
		t.Fatal("duplicate batch changed balances")
	}
}

func TestBrokerRefusals(t *testing.T) {
	entry := Action{Kind: "sell", ID: "s", Asset: "SOL", Quantity: "20", Price: "99", TTLMS: 5}
	for name, a := range map[string]Action{
		"locked":     {ID: "a", Kind: "withdraw", Asset: "SOL", Quantity: "1"},
		"protected":  {ID: "a", Kind: "sell", Asset: "SOL", Quantity: "1", Price: "100", TTLMS: 5},
		"latency":    {ID: "a", Kind: "buy", Asset: "SOL", Quantity: "1", Price: "100", TTLMS: 5, LatencyMS: 5},
		"no exit":    {ID: "x", Kind: "close", OrderID: "s", Price: "100", TTLMS: 2},
		"price step": {ID: "q", Kind: "bid", Asset: "SOL", Price: "100.01", Quantity: "1"},
		"duplicate":  {ID: "s", Kind: "tick"},
		"min":        {ID: "a", Kind: "buy", Asset: "SOL", Quantity: "0.019", Price: "1", TTLMS: 1},
		"max":        {ID: "a", Kind: "buy", Asset: "SOL", Quantity: "31", Price: "1", TTLMS: 1},
		"fee":        {ID: "a", Kind: "buy", Asset: "SOL", Quantity: "1", Price: "1", TTLMS: 1, FeeAsset: "USDT"},
		"time":       {ID: "q", Kind: "tick", AtMS: -1},
		"invalid":    {ID: "q", Kind: "invalid"},
	} {
		t.Run(name, func(t *testing.T) {
			r, err := ReplayOrders(sampleBatch(entry, a))
			if err == nil || !strings.Contains(err.Error(), "events[1]") || !reflect.DeepEqual(r, BrokerReport{}) {
				t.Fatalf("%v %+v", err, r)
			}
		})
	}
	entry.FeeAsset, entry.FeeBps = "FEE", "50"
	if _, err := ReplayOrders(sampleBatch(entry, Action{ID: "q", Kind: "bid", Asset: "SOL", Price: "100", Quantity: "20"})); err == nil || !strings.Contains(err.Error(), "commission") {
		t.Fatalf("expected refusal of unfunded third-party fee, got %v", err)
	}
}
