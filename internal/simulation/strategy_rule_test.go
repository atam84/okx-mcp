package simulation

import "testing"

func TestStrategyRules(t *testing.T) {
	p := botProgram()
	p.DCA = nil
	p.Strategy = &StrategyRule{"10", "15", "7", "10", 1}
	a, err := NewAutomation(p)
	if err != nil {
		t.Fatal(err)
	}
	observe(t, a, Quote{1, "11", "12", "2", "2"}, "above_entry")
	d := observe(t, a, Quote{2, "9", "10", "2", "2"}, "entry")
	observe(t, a, Quote{3, "9", "10", "2", "2"}, "holding")
	if sold := observe(t, a, Quote{4, "15", "16", "2", "2"}, "target"); sold.Cycle != d.Cycle {
		t.Fatal(sold)
	}
	observe(t, a, Quote{5, "9", "10", "2", "2"}, "entry_limit")
	a, _ = NewAutomation(p)
	observe(t, a, Quote{1, "9", "10", "2", "2"}, "entry")
	observe(t, a, Quote{2, "7", "8", "0", "2"}, "stop_pending_insufficient_depth")
	if sold := observe(t, a, Quote{3, "11", "12", "2", "2"}, "stop"); sold.Fill.Price != "11" {
		t.Fatal(sold)
	}
	observe(t, a, Quote{4, "9", "10", "2", "2"}, "halted")
	p.Strategy.Stop = "10"
	if _, err := NewAutomation(p); err == nil {
		t.Fatal("bad stop")
	}
}
