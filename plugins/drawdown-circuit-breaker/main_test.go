package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/atam84/okx-mcp/sdk/go"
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

// One undated row must name its location instead of failing the batch with a
// generic message (B06).
func TestFieldErrors(t *testing.T) {
	undated := loss("-1", "2026-12-01T21:00:00Z")
	undated["thesis_id"] = "b"
	undated["status_history"].([]any)[0].(object)["at"] = nil
	for _, c := range []struct {
		in   input
		want plugin.FieldError
	}{
		{input{Capital: 1000, AsOf: "2026-12-01", Theses: []object{loss("-1", "2026-12-01T20:00:00Z"), undated}}, plugin.FieldError{Field: "theses[1].status_history[0].at", Rule: "timestamp_required"}},
		{input{Capital: 1000, AsOf: "2026-12-01", Theses: []object{loss("-1", "a"), loss("-1", "a")}}, plugin.FieldError{Field: "theses[0].status_history[0].at", Rule: "timestamp_required"}},
		{input{Capital: 0, AsOf: "2026-12-01", Theses: []object{}}, plugin.FieldError{Field: "account_size", Rule: "positive_number"}},
		{input{Capital: 1, AsOf: "2026-12-01", Theses: []object{}, Config: object{"cooldown_hours": json.Number("-1")}}, plugin.FieldError{Field: "config.cooldown_hours", Rule: "positive_number"}},
	} {
		var got plugin.FieldError
		if _, err := analyze(c.in); !errors.As(err, &got) || got != c.want || !got.Valid() {
			t.Fatal(err, c.want)
		}
	}
	dup := []object{loss("-1", "2026-12-01T20:00:00Z"), loss("-1", "2026-12-01T20:00:00Z")}
	var got plugin.FieldError
	if _, err := analyze(input{Capital: 1, AsOf: "2026-12-01", Theses: dup}); !errors.As(err, &got) || got.Field != "theses[1].thesis_id" || got.Rule != "duplicate" {
		t.Fatal(err)
	}
}

// A gain and a loss closed in the same second must not hide a losing streak.
// Sorting by ticker put the UNI stop before the XLM take-profit (B09).
func TestTiedClosesCountLossesLast(t *testing.T) {
	closed := func(id, ticker, amount, at string) object {
		c := loss(amount, at)
		c["thesis_id"], c["ticker"] = id, ticker
		return c
	}
	for _, order := range [][]int{{0, 1, 2}, {2, 1, 0}, {1, 0, 2}} {
		all := []object{closed("a", "UNI-USDT", "-2", "2026-11-12T11:52:30Z"), closed("b", "XLM-USDT", "3", "2026-11-12T11:52:30Z"), closed("c", "SOL-USDT", "-1", "2026-11-12T15:00:00Z")}
		var theses []object
		for _, i := range order {
			theses = append(theses, all[i])
		}
		r, err := analyze(input{Capital: 1000, AsOf: "2026-11-12", Theses: theses})
		if err != nil || r["metrics"].(object)["consecutive_losses"] != 2 || r["recommendation"] != "COOLDOWN" {
			t.Fatal(order, r, err)
		}
	}
}
