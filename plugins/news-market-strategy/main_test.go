package main

import "testing"

func TestCompare(t *testing.T) {
	i := input{Quantity: 10, Price: 100, Future: 100, Cost: 100}
	o, e := analyze(i)
	if e != nil || len(o.Scenarios) != 4 || o.Scenarios[0].Difference != 0 || o.Scenarios[2].Difference != -5 || o.Scenarios[3].Final != 990 {
		t.Fatal(o, e)
	}
	i.Quantity = -1
	if _, e = analyze(i); e == nil {
		t.Fatal("short position")
	}
}
func TestRotation(t *testing.T) {
	i := input{Quantity: 10, Price: 100, Future: 90, Cost: 100, Alternative: &alternative{"BTC", 1, 1}}
	o, e := analyze(i)
	if e != nil || o.BreakEven >= 99 || o.BreakEven <= 98 || *o.Scenarios[3].RotatedValue >= 990 || o.Scenarios[3].ReentryQuantity <= 10 {
		t.Fatal(o, e)
	}
	i.Future = o.BreakEven
	o, e = analyze(i)
	if e != nil || o.Scenarios[3].ReentryQuantity < 9.99999 || o.Scenarios[3].ReentryQuantity > 10.00001 {
		t.Fatal(o, e)
	}
}
