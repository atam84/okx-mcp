package main

import (
	"github.com/atam84/okx-mcp/sdk/go/news"
	"testing"
)

func TestWindow(t *testing.T) {
	i := input{nil, 60000, 180000, 1, 10, []news.Point{{MS: 60000, Price: 5, Benchmark: 2}, {MS: 120000, Price: 100, Benchmark: 100}, {MS: 180000, Price: 102, Benchmark: 101}}}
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
func TestStats(t *testing.T) {
	h := sample{1, []news.Point{{MS: 60000, Price: 100, Benchmark: 100}, {MS: 120000, Price: 110, Benchmark: 100}}}
	i := input{Available: 120000, Minutes: 1, History: []sample{h}}
	s, e := summarize(i)
	if e != nil || !s.Small || s.Median < 999 || s.Positive != 1 {
		t.Fatal(s, e)
	}
	i.History = append(i.History, h)
	if _, e = summarize(i); e == nil {
		t.Fatal("overlap")
	}
	i.History = i.History[:1]
	i.Available--
	if _, e = summarize(i); e == nil {
		t.Fatal("future sample")
	}
}
