package simulation

import (
	"reflect"
	"strings"
	"testing"
)

func portfolio(events ...Event) Scenario {
	return Scenario{Initial: []Allocation{
		{Asset: "SOL", Protected: "60", Available: "20", PriceUSDT: "100"},
		{Asset: "USDT", Available: "2000"},
		{Asset: "ETH", PriceUSDT: "2000"},
	}, Events: events}
}

func replay(t *testing.T, s Scenario) Report {
	t.Helper()
	r, err := Replay(s)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestOpenCyclesAndSharedFlows(t *testing.T) {
	sale := Event{Kind: "sell", CycleID: "s1", Asset: "SOL", Amount: "5", Received: "500"}
	r := replay(t, portfolio(sale))
	if r.ManagedUSDT != "10000" || r.PassiveUSDT != "10000" || r.DifferenceUSDT != "0" ||
		r.Balances[0].Available != "15" || r.Balances[0].Total != "75" || r.Balances[1].Reserved != "500" ||
		r.Balances[1].Available != "2000" || r.Balances[1].Gains != "0" || len(r.OpenCycles) != 1 {
		t.Fatalf("a reserve transfer changed wealth: %+v", r)
	}
	// While both cycles are open, both assets have free and reserved funds.
	r = replay(t, portfolio(sale,
		Event{Kind: "buy", CycleID: "b1", Asset: "SOL", Amount: "2000", Received: "20"},
		Event{Kind: "deposit", Asset: "USDT", Amount: "50"},
		Event{Kind: "withdraw", Asset: "SOL", Amount: "3.25"},
	))
	sol, cash := r.Balances[0], r.Balances[1]
	if sol.Protected != "60" || sol.Available != "11.75" || sol.Reserved != "20" || sol.Passive != "76.75" || sol.NetFlow != "-3.25" ||
		cash.Reserved != "500" || cash.Available != "50" || cash.Passive != "2050" || cash.NetFlow != "50" ||
		r.ManagedUSDT != "9725" || r.DifferenceUSDT != "0" || len(r.OpenCycles) != 2 || r.OpenCycles[0].ReservedAsset != "USDT" || r.OpenCycles[1].ReservedAsset != "SOL" {
		t.Fatalf("external flows or reservations: %+v", r)
	}
}

func TestGainsAndLossesStaySeparate(t *testing.T) {
	s := portfolio(
		Event{Kind: "buy", CycleID: "h", Asset: "ETH", Amount: "500", Received: "0.25"},
		Event{Kind: "sell", CycleID: "b", Asset: "SOL", Amount: "5", Received: "499.5"},
		Event{Kind: "close", CycleID: "b", Asset: "SOL", Amount: "499.50", Received: "4.940599"},
		Event{Kind: "close", CycleID: "h", Asset: "ETH", Amount: "0.25", Received: "504.0409"},
		Event{Kind: "withdraw", Asset: "USDT", Amount: "2000"},
	)
	r := replay(t, s)
	if len(r.OpenCycles) != 0 || len(r.ClosedCycles) != 2 || r.ClosedCycles[0].Net != "-0.059401" || r.ClosedCycles[1].Net != "4.0409" ||
		r.Balances[0].Available != "19.940599" || r.Balances[0].Gains != "0" || r.Balances[1].Gains != "4.0409" || r.Balances[1].Available != "0" ||
		r.ManagedUSDT != "7998.1008" || r.PassiveUSDT != "8000" || r.DifferenceUSDT != "-1.8992" {
		t.Fatalf("%+v", r)
	}
}

func TestIndependentReservesAndFourPockets(t *testing.T) {
	r := replay(t, portfolio(
		Event{Kind: "sell", CycleID: "s1", Asset: "SOL", Amount: "10", Received: "1000"},
		Event{Kind: "sell", CycleID: "s2", Asset: "SOL", Amount: "5", Received: "495"},
		Event{Kind: "close", CycleID: "s2", Asset: "SOL", Amount: "495", Received: "5.2"},
		Event{Kind: "buy", CycleID: "b1", Asset: "SOL", Amount: "400", Received: "4"},
	))
	sol := r.Balances[0]
	if sol.Protected != "60" || sol.Available != "10" || sol.Reserved != "4" || sol.Gains != "0.2" || sol.Total != "74.2" ||
		r.Balances[1].Reserved != "1000" || r.OpenCycles[0].CycleID != "s1" || r.DifferenceUSDT != "20" {
		t.Fatalf("incorrect allocation %+v", r)
	}
}

func TestRefuseDoubleUse(t *testing.T) {
	sale := Event{Kind: "sell", CycleID: "s1", Asset: "SOL", Amount: "20", Received: "2000"}
	buy := Event{Kind: "buy", CycleID: "b1", Asset: "ETH", Amount: "2000", Received: "1"}
	end := Event{Kind: "close", CycleID: "b1", Asset: "ETH", Amount: "1", Received: "2001"}
	for name, events := range map[string][]Event{
		"sell protected":       {sale, {Kind: "sell", CycleID: "s2", Asset: "SOL", Amount: "1", Received: "100"}},
		"withdraw protected":   {{Kind: "withdraw", Asset: "SOL", Amount: "21"}},
		"reuse buy proceeds":   {buy, {Kind: "sell", CycleID: "s2", Asset: "ETH", Amount: "1", Received: "2000"}},
		"reuse sale proceeds":  {sale, buy, {Kind: "buy", CycleID: "b2", Asset: "ETH", Amount: "1", Received: "0.01"}},
		"withdraw reserve":     {sale, buy, {Kind: "withdraw", Asset: "USDT", Amount: "1"}},
		"spend isolated gains": {buy, end, {Kind: "buy", CycleID: "b2", Asset: "ETH", Amount: "2001", Received: "1"}},
		"wrong pair":           {buy, {Kind: "close", CycleID: "b1", Asset: "SOL", Amount: "1", Received: "100"}},
		"wrong reserve":        {sale, {Kind: "close", CycleID: "s1", Asset: "SOL", Amount: "2001", Received: "20"}},
		"partial reserve":      {sale, {Kind: "close", CycleID: "s1", Asset: "SOL", Amount: "1", Received: "1"}},
		"unknown cycle":        {end},
		"duplicate close":      {buy, end, end},
		"reopen":               {buy, end, buy},
		"no top up after loss": {buy, {Kind: "close", CycleID: "b1", Asset: "ETH", Amount: "1", Received: "1999"}, {Kind: "withdraw", Asset: "USDT", Amount: "2000"}},
	} {
		t.Run(name, func(t *testing.T) {
			r, err := Replay(portfolio(events...))
			if err == nil || !strings.Contains(err.Error(), "events[") || !reflect.DeepEqual(r, Report{}) {
				t.Fatalf("expected atomic rejection, got %+v %v", r, err)
			}
		})
	}
}

func TestExactValuationAndExternalFlows(t *testing.T) {
	const tiny = "0.00000000000000000001"
	r := replay(t, Scenario{Initial: []Allocation{{Asset: " x ", PriceUSDT: tiny}}, Events: []Event{
		{Kind: "deposit", Asset: "X", Amount: "0.1"}, {Kind: "deposit", Asset: "X", Amount: "0.2"},
		{Kind: "withdraw", Asset: "X", Amount: "0.3"}, {Kind: "deposit", Asset: "X", Amount: tiny},
	}})
	if r.ManagedUSDT != "0."+strings.Repeat("0", 39)+"1" || r.PassiveUSDT != r.ManagedUSDT || r.Balances[0].NetFlow != tiny || r.Balances[1].Asset != "USDT" {
		t.Fatalf("unexpected rounding: %+v", r)
	}
}

func TestInvalidInputs(t *testing.T) {
	for _, s := range []Scenario{
		{}, {Initial: make([]Allocation, 101)}, portfolio(make([]Event, 1001)...),
		{Initial: []Allocation{{Asset: "USDT"}, {Asset: " usdt "}}},
		{Initial: []Allocation{{Asset: "USDT", PriceUSDT: "0.99"}}},
		{Initial: []Allocation{{Asset: "SOL"}}},
		{Initial: []Allocation{{Asset: "SOL-USDT", PriceUSDT: "1"}}},
		{Initial: []Allocation{{Asset: "SOL", PriceUSDT: "1", Protected: "-1"}}},
		{Initial: []Allocation{{Asset: "SOL", PriceUSDT: "1", Available: "1.000000000000000000001"}}},
		portfolio(Event{Kind: "deposit", Asset: "SOL", Amount: "0"}),
		portfolio(Event{Kind: "deposit", Asset: "SOL", Amount: "1e10"}),
		portfolio(Event{Kind: "deposit", Asset: "BTC", Amount: "1"}),
		portfolio(Event{Kind: "withdraw", Asset: "SOL", Amount: "1", Received: "2"}),
		portfolio(Event{Kind: "sell", Asset: "SOL", Amount: "1", Received: "1"}),
		portfolio(Event{Kind: "buy", Asset: "USDT", Amount: "1", Received: "1", CycleID: "x"}),
		portfolio(Event{Kind: "buy", Asset: "SOL", Amount: "1", Received: "1/2", CycleID: "x"}),
		portfolio(Event{Kind: "transfer", Asset: "USDT", Amount: "1"}),
	} {
		if _, err := Replay(s); err == nil {
			t.Errorf("accepted invalid input: %+v", s)
		}
	}
}
