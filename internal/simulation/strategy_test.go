package simulation

import (
	"os"
	"testing"
)

func fixture(t *testing.T, name string) Backtest {
	t.Helper()
	f, err := os.Open("../../examples/backtest/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	in, err := DecodeBacktest(f)
	if err != nil {
		t.Fatal(err)
	}
	return in
}
func replayStrategy(t *testing.T, in Backtest) BacktestReport {
	t.Helper()
	out, err := RunBacktest(in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func TestUptrendBarriers(t *testing.T) {
	for _, tc := range []struct{ mark, trigger, net string }{
		{"101", "target", "1.596202"}, {"99", "stop", "-2.395802"}, {"100", "deadline", "-0.3998"},
	} {
		in := fixture(t, "up")
		in.Plans[0].TTLMS = 70
		in.Plans[0].HoldMS = 120
		in.Events[1].Price = tc.mark
		in.Events[2].Price = tc.mark
		if tc.trigger == "deadline" {
			in.Events[2].AtMS = 270
		}
		r := replayStrategy(t, in)
		a := r.Attempts[0]
		if a.State != "closed" || a.Unit != "USDT" || a.Net != tc.net || a.Trigger != tc.trigger {
			t.Fatalf("%+v", a)
		}
	}
}
func TestPartialExitAndAbstention(t *testing.T) {
	in := fixture(t, "up")
	in.Events[0].Quantity = "1"
	in.Events[2].AtMS = 249
	r := replayStrategy(t, in)
	if r.Attempts[0].State != "open" || len(r.Broker.Fills) != 1 || r.Broker.Orders[0].Status != "cancelled" || r.Broker.Orders[1].Quantity != "0.999" {
		t.Fatalf("%+v", r)
	}
	in.Plans[0].Regime = "neutral"
	r = replayStrategy(t, in)
	if r.Attempts[0].State != "abstained" || len(r.Broker.Orders) != 0 {
		t.Fatalf("%+v", r)
	}
	in.Plans[0].Regime = "uptrend"
	in.Plans[0].Quantity = "10"
	r = replayStrategy(t, in)
	if r.Attempts[0].Reason != "size_cap" {
		t.Fatalf("%+v", r)
	}
}

func TestDowntrendInventory(t *testing.T) {
	in := fixture(t, "down")
	r := replayStrategy(t, in)
	a := r.Attempts[0]
	if a.Unit != "SOL" || a.Net != "0.015982" || a.Target != "99.4" || a.Stop != "100.4" || a.Trigger != "target" ||
		r.Broker.Portfolio.Balances[1].Residual != "0.018" || r.Broker.Portfolio.Balances[1].Available != "2000" {
		t.Fatalf("%+v", r)
	}
	in.Events[1].Price = "101"
	in.Events[2].Price = "101"
	r = replayStrategy(t, in)
	if a = r.Attempts[0]; a.Trigger != "stop" || a.Net != "-0.023978" || r.Broker.Portfolio.Balances[0].Protected != "60" || r.Broker.Portfolio.Balances[1].Available != "2000" {
		t.Fatalf("%+v", r)
	}
	in.Initial[0].Available = "0"
	r = replayStrategy(t, in)
	if len(r.Broker.Orders) != 0 || r.Attempts[0].State != "abstained" {
		t.Fatal("spent protected inventory")
	}
	in.SellAssets = nil
	if replayStrategy(t, in).Attempts[0].Reason != "sale_not_authorized" {
		t.Fatal("missing allowlist ignored")
	}
}

func TestDowntrendSuspended(t *testing.T) {
	in := fixture(t, "down")
	in.Events = append(in.Events[:1:1], append([]Action{{Kind: "feed_lost", ID: "halt", AtMS: 175}}, in.Events[1:]...)...)
	r := replayStrategy(t, in)
	if r.Attempts[0].Reason != "exit_suspended" || len(r.Broker.Orders) != 1 || r.Broker.Portfolio.OpenCycles[0].Reserved != "199.8" {
		t.Fatalf("%+v", r)
	}
}
