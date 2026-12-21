package main

import (
	"github.com/atam84/okx-mcp/sdk/go/news"
	"testing"
)

func TestWindow(t *testing.T) {
	i := input{60000, 180000, 1, 10, []news.Point{{MS: 60000, Price: 5, Benchmark: 2}, {MS: 120000, Price: 100, Benchmark: 100}, {MS: 180000, Price: 102, Benchmark: 101}}}
	o, e := analyze(i)
	if e != nil || o.Entry != 120000 || o.Net >= 180 || o.Net < 179 || o.Excess > 80 {
		t.Fatal(o, e)
	}
	i.AsOf--
	if _, e = analyze(i); e == nil {
		t.Fatal("future quote")
	}
	i.AsOf++
	i.Points = i.Points[2:]
	if _, e = analyze(i); e == nil {
		t.Fatal("missing entry")
	}
}
