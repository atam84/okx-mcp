package main

import (
	"encoding/json"
	"fmt"
	"testing"
)

func loss(amount string, at string) object {
	return object{"thesis_id": at, "ticker": "BTC-USDT", "status": "CLOSED",
		"outcome":        object{"pnl_dollars": json.Number(amount)},
		"status_history": []any{object{"status": "CLOSED", "at": at, "realized_pnl": json.Number(amount)}}}
}

func TestDailyLimits(t *testing.T) {
	for _, capital := range []int{1, 35, 100, 125, 1000, 10000} {
		for delta := -1; delta <= 1; delta++ {
			amount := fmt.Sprintf("%.3f", -float64(capital*20+delta)/1000)
			r, err := analyze(input{Capital: float64(capital), AsOf: "2026-12-01", Theses: []object{loss(amount, "2026-12-02T00:59:59+01:00")}})
			if err != nil || (r["recommendation"] == "HALTED") != (delta >= 0) {
				t.Fatal(capital, amount, r, err)
			}
		}
	}
}

func TestStreakAndLedger(t *testing.T) {
	in := input{Capital: 1000, AsOf: "2026-12-01", Theses: []object{
		loss("-1", "2026-12-01T23:00:00Z"), loss("-1", "2026-12-01T21:00:00Z"), loss("0", "2026-12-01T22:00:00Z"),
	}}
	r, err := analyze(in)
	if err != nil || r["recommendation"] != "TRADING_ALLOWED" || r["metrics"].(object)["consecutive_losses"] != 1 {
		t.Fatal(r, err)
	}
	row := in.Theses[0]["status_history"].([]any)[0].(object)
	row["shares_sold"] = 1
	delete(row, "realized_pnl")
	r, err = analyze(in)
	if err != nil || r["data_quality"] != "PARTIAL" || r["recommendation"] != "HALTED" || len(r["warnings"].([]string)) != 2 {
		t.Fatal(r, err)
	}
}
