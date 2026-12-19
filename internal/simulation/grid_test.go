package simulation

import "testing"

func TestGrid(t *testing.T) {
	p := botProgram()
	p.DCA, p.Grid = nil, &Grid{Levels: []string{"5", "10", "15"}}
	a, err := NewAutomation(p)
	if err != nil {
		t.Fatal(err)
	}
	top := observe(t, a, Quote{1, "9", "10", "2", "2"}, "grid_entry")
	if top.Level != "10" || top.Fill.Spent != "10" {
		t.Fatal(top)
	}
	observe(t, a, Quote{2, "8", "9", "2", "2"}, "no_grid_signal")
	low := observe(t, a, Quote{3, "4", "5", "3", "3"}, "grid_entry")
	if low.Level != "5" || low.Fill.Spent != "10.5" {
		t.Fatal(low)
	}
	observe(t, a, Quote{4, "15", "16", "1", "1"}, "insufficient_depth")
	if d := observe(t, a, Quote{5, "15", "16", "3", "3"}, "grid_exit"); d.Cycle != low.Cycle || d.Fill.Quantity != "2" {
		t.Fatal(d)
	}
	if d := observe(t, a, Quote{6, "15", "16", "3", "3"}, "grid_exit"); d.Cycle != top.Cycle {
		t.Fatal(d)
	}
	if d := observe(t, a, Quote{7, "9", "10", "2", "2"}, "grid_entry"); d.Cycle == top.Cycle || d.Fill.Spent != "10" {
		t.Fatal(d)
	}
}

func TestGridInvalid(t *testing.T) {
	p := botProgram()
	p.Grid = &Grid{Levels: []string{"1", "2"}}
	if _, err := NewAutomation(p); err == nil {
		t.Fatal("mixed rules")
	}
	p.DCA = nil
	for _, levels := range [][]string{{"1"}, {"1", "1"}, {"2", "1"}, {"1.1", "2"}, {"200", "201"}} {
		p.Grid.Levels = levels
		if _, err := NewAutomation(p); err == nil {
			t.Fatal(levels)
		}
	}
}
