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
