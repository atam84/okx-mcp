package main

import (
	"encoding/json"
	"testing"
)

func TestThresholds(t *testing.T) {
	n := func(s string) json.Number { return json.Number(s) }
	ev := object{"total_score": n("28"), "dimensions": []any{}, "red_flags": []any{}, "inputs": object{"max_drawdown_pct": n("35"), "slippage_tested": true}, "expectancy": n("0.3"), "profit_factor": n("1.29")}
	row := object{"eval": ev}
	check := func(count int, want string) {
		rows := make([]any, count)
		for i := range rows {
			rows[i] = row
		}
		got, err := analyze(input{object{"strategy_id": "x", "iterations": rows}})
		if err != nil || got["recommendation"] != want {
			t.Fatal(got, err)
		}
	}
	check(1, "continue")
	check(2, "continue")
	ev["expectancy"] = n("0.299")
	check(2, "pivot")
	check(3, "abandon")
	delete(ev, "profit_factor")
	check(3, "review_required")
	ev["profit_factor_status"] = "NO_LOSSES"
	check(2, "continue")
	ev["inputs"].(object)["max_drawdown_pct"] = n("35.01")
	check(1, "pivot")
}
func TestTimeOrder(t *testing.T) {
	ev := object{"total_score": json.Number("30"), "dimensions": []any{}, "red_flags": []any{}, "inputs": object{}}
	rows := []any{object{"eval": ev, "timestamp": "2026-01-01T12:00Z"}, object{"eval": ev, "timestamp": "2026-01-01T13:00+02:00"}}
	if _, _, err := history(rows); err == nil {
		t.Fatal("out of order")
	}
}
