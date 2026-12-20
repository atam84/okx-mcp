package main

import (
	"encoding/json"
	"testing"
)

func TestStressBoundary(t *testing.T) {
	n := func(s string) json.Number { return json.Number(s) }
	d := object{"total_trades": n("200"), "win_rate": n("100"), "avg_loss_pct": n("1"), "max_drawdown_pct": n("10"), "years_tested": n("10"), "num_parameters": n("4"), "slippage_tested": false, "market": "crypto-perp", "avg_holding_hours": n("16"), "funding_rate_8h_pct": n("0.02")}
	for _, c := range []struct {
		win      string
		included bool
		decision string
	}{{"0.36", false, "REJECT"}, {"0.36000001", false, "DEPLOY"}, {"0.12", true, "REJECT"}, {"0.120001", true, "DEPLOY"}} {
		d["avg_win_pct"] = n(c.win)
		d["costs_included"] = c.included
		r, e := analyze(d)
		if e != nil || r["decision"] != c.decision || r["crypto_friction"].(object)["round_trip_cost_pct"] != 0.24 {
			t.Fatal(r, e)
		}
	}
	delete(d, "avg_holding_hours")
	if _, err := analyze(d); err == nil {
		t.Fatal("missing duration")
	}
}
