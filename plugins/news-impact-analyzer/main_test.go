package main

import (
	"github.com/atam84/okx-mcp/sdk/go/news"
	"testing"
)

func TestImpact(t *testing.T) {
	a, b := 100., 101.
	i := input{news.Article{URL: "https://example.org/a", Title: "ADA partnership", Source: "example", PublishedMS: 1, ReceivedMS: 2, AvailableMS: 3}, 3, &a, &b}
	o, e := analyze(i)
	if e != nil || o.Assessment != "REVIEW" || *o.Reaction < 99 {
		t.Fatal(o, e)
	}
	i.AsOf = 2
	if _, e = analyze(i); e == nil {
		t.Fatal("future data")
	}
}
