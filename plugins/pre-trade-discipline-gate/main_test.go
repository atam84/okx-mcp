package main

import "testing"

func TestNoOfflineApproval(t *testing.T) {
	for mask := range 8 {
		for i, value := range []any{"0", "5", "5.0000000000000001", nil, false, "-1"} {
			row := object{"symbol": "BTC-USDT", "order_intent": "entry-ready",
				"entry_in_written_plan": mask&1 != 0, "stop_predefined": mask&2 != 0, "size_within_plan": mask&4 != 0,
				"planned_risk_dollars": "5", "actual_risk_dollars": value}
			result, err := analyze(input{AsOf: "2026-12-02T00:30:00+01:00", Candidates: []object{
				{"symbol": "ETH-USDT", "intent": "WATCHLIST"}, row, {"symbol": "BTC-USDT"},
			}})
			want := "REVIEW_REQUIRED"
			if mask != 7 || i == 2 {
				want = "NO_GO"
			}
			if err != nil || result["overall_decision"] != want || result["as_of"] != "2026-12-01T23:30:00+00:00" {
				t.Fatal(mask, value, result, err)
			}
		}
	}
}
func TestRiskComparison(t *testing.T) {
	for _, pair := range [][2]string{{"1e-400", "0"}, {"1e100", "9e99"}, {"1.002", "1.00190"}, {"5.00000000000000001", "5"}} {
		a, b := parseRisk(pair[0]), parseRisk(pair[1])
		if !a.exceeds(b) || b.exceeds(a) || a.exceeds(a) {
			t.Fatal(pair)
		}
	}
	if parseRisk("1.00").exceeds(parseRisk("1")) || parseRisk("NaN") != nil {
		t.Fatal("invalid comparison")
	}
}

// GO is reachable with a fresh regime and a same-day breaker, as in the
// original script, and every degraded input keeps review or NO_GO (B04).
func TestGoWithFreshReports(t *testing.T) {
	ready := func() object {
		return object{"symbol": "SOL-USDT", "order_intent": "ENTRY_READY", "entry_in_written_plan": true, "stop_predefined": true, "size_within_plan": true,
			"planned_risk_dollars": "5", "actual_risk_dollars": "4.5"}
	}
	fresh := object{"zone": "RISK_ON", "as_of": "2026-12-21T09:00:00Z", "score": 72}
	allowed := object{"recommendation": "TRADING_ALLOWED", "as_of_date": "2026-12-21"}
	run := func(candidates []object, r, b object) object {
		out, err := analyze(input{AsOf: "2026-12-21T10:00:00Z", Candidates: candidates, MarketRegime: r, CircuitBreaker: b})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := run([]object{{"symbol": "ETH-USDT", "intent": "WATCHLIST"}, ready()}, fresh, allowed)
	if out["overall_decision"] != "GO" || out["market_context"].(object)["age_hours"] != 1.0 || out["inputs"].(object)["circuit_breaker_decision"] != "TRADING_ALLOWED" {
		t.Fatal(out)
	}
	if reasons := out["candidate_results"].([]object)[1]["reasons"].([]string); len(reasons) != 0 {
		t.Fatal(reasons)
	}
	missing := ready()
	delete(missing, "actual_risk_dollars")
	noStop := ready()
	noStop["stop_predefined"] = false
	buyBack := ready()
	buyBack["stop_predefined"], buyBack["closes"] = false, "2412345678901234567"
	badRef := ready()
	badRef["stop_predefined"], badRef["closes"] = false, "SOL-sale"
	stopAndBad := ready()
	stopAndBad["closes"] = 42
	for _, c := range []struct {
		name       string
		candidates []object
		regime     object
		breaker    object
		want       string
	}{
		{"stale regime", []object{ready()}, object{"zone": "RISK_ON", "as_of": "2026-12-20T09:59:00Z"}, allowed, "REVIEW_REQUIRED"},
		{"future regime", []object{ready()}, object{"zone": "RISK_ON", "as_of": "2026-12-21T10:06:00Z"}, allowed, "REVIEW_REQUIRED"},
		{"date-only regime", []object{ready()}, object{"zone": "RISK_ON", "as_of": "2026-12-21"}, allowed, "REVIEW_REQUIRED"},
		{"risk off", []object{ready()}, object{"zone": "RISK_OFF", "as_of": "2026-12-21T09:00:00Z"}, allowed, "REVIEW_REQUIRED"},
		{"no regime", []object{ready()}, nil, allowed, "REVIEW_REQUIRED"},
		{"no breaker", []object{ready()}, fresh, nil, "REVIEW_REQUIRED"},
		{"cooldown", []object{ready()}, fresh, object{"recommendation": "COOLDOWN", "as_of_date": "2026-12-21"}, "NO_GO"},
		{"yesterday breaker", []object{ready()}, fresh, object{"recommendation": "TRADING_ALLOWED", "as_of_date": "2026-12-20"}, "REVIEW_REQUIRED"},
		{"missing risk", []object{missing}, fresh, allowed, "REVIEW_REQUIRED"},
		{"no stop", []object{noStop}, fresh, allowed, "NO_GO"},
		{"buy-back closing a sale", []object{buyBack}, fresh, allowed, "GO"},
		{"buy-back on a stale regime", []object{buyBack}, object{"zone": "RISK_ON", "as_of": "2026-12-20T09:59:00Z"}, allowed, "REVIEW_REQUIRED"},
		{"buy-back in cooldown", []object{buyBack}, fresh, object{"recommendation": "COOLDOWN", "as_of_date": "2026-12-21"}, "NO_GO"},
		{"buy-back with a bad reference", []object{badRef}, fresh, allowed, "NO_GO"},
		{"stop with a bad reference", []object{stopAndBad}, fresh, allowed, "NO_GO"},
		{"watchlist only", []object{{"symbol": "ETH-USDT", "intent": "WATCHLIST"}}, fresh, allowed, "NO_ACTIONABLE_ORDERS"},
		{"unknown intent", []object{ready(), {"symbol": "BTC-USDT"}}, fresh, allowed, "REVIEW_REQUIRED"},
	} {
		if out := run(c.candidates, c.regime, c.breaker); out["overall_decision"] != c.want {
			t.Fatal(c.name, out)
		}
	}
	got := run([]object{buyBack}, fresh, allowed)["candidate_results"].([]object)[0]
	if got["closes"] != "2412345678901234567" || got["checklist_answers"].(object)["closes"] != "2412345678901234567" || len(got["reasons"].([]string)) != 0 {
		t.Fatal(got)
	}
}
