package main

import (
	"encoding/json"
	"testing"
)

func TestStressBoundary(t *testing.T) {
	n := func(s string) json.Number { return json.Number(s) }
	d := object{"total_trades": n("200"), "win_rate": n("100"), "avg_loss_pct": n("1"), "max_drawdown_pct": n("10"), "years_tested": n("10"), "num_parameters": n("4"), "slippage_tested": true, "market": "crypto-perp", "avg_holding_hours": n("16"), "funding_rate_8h_pct": n("0.02")}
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

// slippage_tested and fractional years must reach the evaluation (B05).
func TestSlippageAndFractionalYears(t *testing.T) {
	n := func(s string) json.Number { return json.Number(s) }
	base := func() object {
		return object{"market": "crypto-spot", "total_trades": n("200"), "win_rate": n("55"), "avg_win_pct": n("3"), "avg_loss_pct": n("1"), "max_drawdown_pct": n("10"), "years_tested": n("10"), "num_parameters": n("3"), "slippage_tested": true}
	}
	score := func(r object, name string) any {
		for _, d := range r["dimensions"].([]object) {
			if d["name"] == name {
				return d["score"]
			}
		}
		return nil
	}
	tested, err := analyze(base())
	if err != nil || tested["decision"] != "DEPLOY" || score(tested, "Execution Realism") != 20 || tested["inputs"].(object)["slippage_tested"] != true {
		t.Fatal(tested, err)
	}
	d := base()
	d["slippage_tested"] = false
	untested, err := analyze(d)
	reasons := untested["blocking_reasons"].([]string)
	if err != nil || untested["decision"] != "VALIDATION_REQUIRED" || score(untested, "Execution Realism") != 0 || untested["total_score"] != tested["total_score"].(int)-20 ||
		untested["inputs"].(object)["slippage_tested"] != false || len(reasons) != 1 || reasons[0] != "no_slippage_test" || untested["red_flags"].([]object)[0]["id"] != "no_slippage_test" {
		t.Fatal(untested, err)
	}
	d = base()
	d["years_tested"] = n("0.49")
	short, err := analyze(d)
	if err != nil || short["decision"] != "VALIDATION_REQUIRED" || short["inputs"].(object)["years_tested"] != 0.49 ||
		short["red_flags"].([]object)[0]["message"] != "Only 0.49 years tested — may miss regime changes (minimum 5 recommended)." {
		t.Fatal(short, err)
	}
	for years, robust := range map[string]int{"4.99": 5, "5": 10, "7.5": 15, "9.99": 19, "12": 20} {
		d = base()
		d["years_tested"] = n(years)
		if r, err := analyze(d); err != nil || score(r, "Robustness") != robust {
			t.Fatal(years, r, err)
		}
	}
}
