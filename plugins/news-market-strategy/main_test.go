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
