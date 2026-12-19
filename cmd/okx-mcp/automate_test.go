package main

import (
	"okx-mcp/internal/okx"
	"testing"
)

func TestSpotQuote(t *testing.T) {
	tick := okx.Ticker{InstType: "SPOT", InstID: "ETH-USDT", Ts: "20000", BidPx: "1"}
	q, err := spotQuote(tick, tick.InstID, 20000)
	if err != nil || q.Bid != "1" {
		t.Fatal(q, err)
	}
	for _, now := range []int64{17999, 35001} {
		if _, err := spotQuote(tick, tick.InstID, now); err == nil {
			t.Fatal(now)
		}
	}
	if _, err := spotQuote(tick, "BTC-USDT", 20000); err == nil {
		t.Fatal("wrong instrument")
	}
	if err := runAutomate([]string{"-input", "../../examples/automation/dca.json", "-watch", "1m", "-count", "1"}); err == nil {
		t.Fatal("mixed watch and replay")
	}
}
