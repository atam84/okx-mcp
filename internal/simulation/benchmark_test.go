package simulation

import (
	"reflect"
	"testing"
)

func TestDailyEqualBudget(t *testing.T) {
	in := fixture(t, "benchmark")
	r := replayStrategy(t, in)
	if len(r.Daily) != 2 {
		t.Fatalf("%+v", r.Daily)
	}
	first, last := r.Daily[0], r.Daily[1]
	if first.ExternalUSDT != "75" || first.PassiveUSDT != "10155" || first.DCAUSDT != "10155.899" || first.FeesUSDT != "0.401798" ||
		last.ExternalUSDT != "-101" || last.PassiveUSDT != "8395" || last.DCAUSDT != "8374.82" || last.ManagedUSDT != "8396.596202" ||
		first.DifferenceUSDT != last.DifferenceUSDT || last.DifferenceUSDT != "1.596202" || last.Balances[0].Passive != "79" {
		t.Fatalf("unexpected benchmark %+v", r.Daily)
	}
	in.Events[len(in.Events)-2].Price = "88"
	if !reflect.DeepEqual(replayStrategy(t, in).Daily[0], first) {
		t.Fatal("future mark changed earlier day")
	}
	in.DCA.AmountUSDT = "1100"
	if _, err := RunBacktest(in); err == nil {
		t.Fatal("used cash from a future contribution")
	}
}

func TestDailyOpenCycleAndAbstention(t *testing.T) {
	in := fixture(t, "up")
	in.Events = in.Events[:1]
	p := in.Plans[0]
	p.ID = "abstain"
	p.Regime = "neutral"
	in.Plans = append(in.Plans, p)
	r := replayStrategy(t, in)
	if r.Daily[0].Refusals != 1 || r.Daily[0].Balances[0].Reserved != "1.998" || r.Daily[0].DifferenceUSDT != "-0.2" || r.Daily[0].DCAUSDT != "" {
		t.Fatalf("%+v", r.Daily)
	}
}
