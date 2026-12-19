package simulation

import (
	"reflect"
	"testing"
)

func TestStressAndAccounting(t *testing.T) {
	in := fixture(t, "stress")
	r := replayStrategy(t, in)
	if r.Stressed == nil || r.Stressed.Unfilled != 1 || r.Summary.PartialEntries != 1 || r.Summary.Closed != 1 ||
		r.Summary.SlippageUSDT != "0.2998" || r.Summary.FeesUSDT != "0.3012982" || r.Summary.ClosedNetUSDT != r.Summary.DifferenceUSDT {
		t.Fatalf("%+v %+v %+v", r.Summary, r.Stressed, r.Attempts)
	}
	if !reflect.DeepEqual(in, fixture(t, "stress")) {
		t.Fatal("changed scenario")
	}
	for _, stress := range []Stress{{ExtraLatencyMS: 3000}, {AdverseBps: 100}, {RemoveBps: 10000}} {
		in.Stress = &stress
		if r = replayStrategy(t, in); r.Stressed.Unfilled != 1 {
			t.Fatalf("%+v %+v", stress, r.Stressed)
		}
	}
	in.Stress = &Stress{ExtraFeeBps: 10}
	r = replayStrategy(t, in)
	if parsed(r.Stressed.DifferenceUSDT).Cmp(parsed(r.Summary.DifferenceUSDT)) >= 0 {
		t.Fatal("higher fees ignored")
	}
}

func TestMinuteSignalAndChronology(t *testing.T) {
	in := fixture(t, "up")
	p := &in.Plans[0]
	p.AtMS = 21 * 60000
	for i := 1; i <= 21; i++ {
		p.Minutes = append(p.Minutes, Minute{EndMS: int64(i) * 60000, High: "101", Low: "99", Close: "100", Volume: "1"})
	}
	last := &p.Minutes[20]
	last.High, last.Close, last.Volume = "102", "102", "2"
	in.Events = []Action{{Kind: "ask", ID: "same", Asset: "SOL", AtMS: p.AtMS, Price: "100", Quantity: "5"}, {ID: "end", Kind: "tick", AtMS: p.AtMS + 4000}}
	p.LatencyMS = 0
	if r := replayStrategy(t, in); r.Summary.Unfilled != 1 {
		t.Fatal("used past liquidity")
	}
	last.Volume = "1"
	if replayStrategy(t, in).Attempts[0].Reason != "minute_unconfirmed" {
		t.Fatal("low volume accepted")
	}
	last.EndMS += 60000
	if _, err := RunBacktest(in); err == nil {
		t.Fatal("lookahead accepted")
	}
	p.Minutes = nil
	in.Events[1].AtMS = 0
	if _, err := RunBacktest(in); err == nil {
		t.Fatal("time reversal accepted")
	}
}
