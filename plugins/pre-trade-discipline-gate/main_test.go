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
