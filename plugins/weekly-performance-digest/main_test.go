package main

import (
	"encoding/json"
	"testing"
)

func TestEmptyAndFlat(t *testing.T) {
	for n, rows := range [][]object{{}, {{"outcome": object{"pnl_dollars": json.Number("0")}}}} {
		result, e := analyze(input{rows})
		if e != nil {
			t.Fatal(e)
		}
		s := sub(result, "summary")
		if s["breakeven"] != n || s["profit_factor"] != nil || s["expectancy"] != 0.0 || sub(result, "metrics")["avg_winner"] != nil {
			t.Fatal(result)
		}
	}
}
func TestShort(t *testing.T) {
	n := func(s string) json.Number { return json.Number(s) }
	row := object{"ticker": "BTC-USDT", "entry": object{"actual_price": n("10"), "actual_date": "2025-01-01T10:00:00+01:00"}, "exit": object{"stop_loss": n("12"), "actual_date": "2025-01-01T10:30Z"}, "position": object{"asset_type": "perpetual", "direction": "SHORT", "quantity": n("1"), "multiplier": n("0.5")}, "outcome": object{"pnl_dollars": n("-2.675")}}
	res, e := analyze(input{[]object{row}})
	if e != nil {
		t.Fatal(e)
	}
	m := sub(res, "metrics")
	if m["r_multiple_avg"] != -2.675 || m["avg_loser"] != -2.68 || m["avg_holding_hours_losers"] != 1.5 {
		t.Fatal(res)
	}
	row["thesis_id"] = "x"
	if _, e = analyze(input{[]object{row, row}}); e == nil {
		t.Fatal("duplicate id")
	}
}
