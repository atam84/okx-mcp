package main

import (
	"okx-mcp/internal/okx"
	"testing"
)

func TestAlertTicks(t *testing.T) {
	pairs := []string{"BTC-USDT"}
	rows := []okx.Ticker{{InstID: pairs[0], InstType: "SPOT", Last: "100", Ts: "50000"}}
	if ticks, err := alertTicks(pairs, rows, 50000); err != nil || ticks[0].Price != "100" {
		t.Fatal(ticks, err)
	}
	if _, err := alertTicks(pairs, rows, 70000); err == nil {
		t.Fatal("stale")
	}
	if _, err := alertTicks(pairs, nil, 50000); err == nil {
		t.Fatal("missing")
	}
}
