package simulation

import (
	"strings"
	"testing"
)

func botProgram() Program {
	return Program{Market: Market{Asset: "ETH", TickSize: "1", LotSize: "0.1", MinSize: "0.1"}, Budget: "21", FeeBps: "10", DCA: &Schedule{StartMS: 10, IntervalMS: 10, Amount: "10"}}
}
func observe(t *testing.T, a *Automation, q Quote, reason string) Decision {
	t.Helper()
	d, err := a.Observe(q)
	if err != nil || d.Reason != reason {
		t.Fatalf("want %s, got %+v err %v", reason, d, err)
	}
	return d
}
func TestSchedule(t *testing.T) {
	a, err := NewAutomation(botProgram())
	if err != nil {
		t.Fatal(err)
	}
	q := Quote{9, "5", "6", "1", "1"}
	observe(t, a, q, "before_start")
	q.AtMS = 10
	observe(t, a, q, "insufficient_depth")
	q.AtMS, q.AskSize = 11, "2"
	d := observe(t, a, q, "scheduled")
	if d.Fill.Spent != "9.6" || d.Fill.Received != "1.5984" {
		t.Fatal(d)
	}
	observe(t, a, q, "duplicate")
	q.AtMS = 19
	observe(t, a, q, "already_bought")
	q.AtMS = 70
	observe(t, a, q, "scheduled")
	q.AtMS = 80
	observe(t, a, q, "budget_complete")
	if len(a.Report().Fills) != 2 {
		t.Fatal(a.Report())
	}
	for _, invalid := range []Quote{{80, "1", "2", "1", "1"}, {79, "1", "2", "1", "1"}, {81, "2", "2", "1", "1"}, {81, "1", "1.5", "1", "1"}, {81, "1", "2", "1", ""}} {
		if _, err := a.Observe(invalid); err == nil {
			t.Fatal(invalid)
		}
	}
}
func TestScheduleRejectsInvalid(t *testing.T) {
	if _, err := DecodeProgram(strings.NewReader(`{"live":true}`)); err == nil {
		t.Fatal("unknown field")
	}
	for _, change := range []func(*Program){
		func(p *Program) { p.DCA = nil }, func(p *Program) { p.Budget = "9" }, func(p *Program) { p.FeeBps = "10000" }, func(p *Program) { p.DCA.IntervalMS = 0 }, func(p *Program) { p.Market.Asset = "eth" },
	} {
		p := botProgram()
		change(&p)
		if _, err := NewAutomation(p); err == nil {
			t.Fatal(p)
		}
	}
}
