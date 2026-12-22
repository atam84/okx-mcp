package main

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestRiskThresholds(t *testing.T) {
	for _, risk := range []int{900, 901, 1124, 1125, 1126} {
		for _, heat := range []int{899, 900, 901, 1000, 1001} {
			record := object{"trade_id": "paper", "planned": object{"thesis_recorded_before_entry": true},
				"actual":    object{"risk_r": fmt.Sprintf("0.%04d", risk), "portfolio_heat_r": fmt.Sprintf("0.%04d", heat)},
				"risk_plan": object{"max_risk_per_trade_r": "0.09", "max_portfolio_heat_r": "0.10"}}
			report, err := analyze(input{record})
			want := "OK"
			switch {
			case risk > 1125 && heat > 1000:
				want = "COOL_DOWN"
			case risk > 1125 || heat > 1000:
				want = "RULE_VIOLATION"
			case risk > 900 || heat > 900:
				want = "REVIEW_REQUIRED"
			}
			if err != nil || report["overall_verdict"] != want {
				t.Fatal(risk, heat, report, err)
			}
		}
	}
}

func TestJournalAndLosses(t *testing.T) {
	row := object{"trade_id": "paper", "journal": object{"notes": "FOMO after a loss, went all-in"}, "monthly": object{"consecutive_losses": json.Number("2")}}
	report, err := analyze(input{row})
	if err != nil || report["overall_verdict"] != "COOL_DOWN" {
		t.Fatal(err, report)
	}
	tags := report["behavioral_pattern_tags"].([]message)
	if len(tags) != 4 || tags[0]["confidence"] != "high" || tags[1]["tag"] != "revenge_trade" || tags[3]["tag"] != "overleverage" {
		t.Fatal(tags)
	}
	row["actual"] = object{"stop": false}
	if _, err := analyze(input{row}); err == nil {
		t.Fatal("boolean stop")
	}
}

// A violation must not come with "did not show a rule violation" (B08).
func TestNoKeepRuleWithViolation(t *testing.T) {
	record := object{"trade_id": "paper", "planned": object{"thesis_recorded_before_entry": true, "market_regime": "restrictive"}, "actual": object{"risk_r": "0.5"}, "risk_plan": object{"max_risk_per_trade_r": "1"}}
	report, err := analyze(input{record})
	if err != nil || report["overall_verdict"] != "RULE_VIOLATION" {
		t.Fatal(report, err)
	}
	for _, rule := range report["next_session_operating_rules"].([]message) {
		if rule["rule"] == keepRule["rule"] {
			t.Fatal("contradictory rule", report)
		}
	}
	clean, err := analyze(input{object{"trade_id": "paper", "planned": object{"thesis_recorded_before_entry": true}, "actual": object{"risk_r": "0.5"}, "risk_plan": object{"max_risk_per_trade_r": "1"}}})
	if rows := clean["next_session_operating_rules"].([]message); err != nil || clean["overall_verdict"] != "OK" || len(rows) != 1 || rows[0]["rule"] != keepRule["rule"] {
		t.Fatal(clean, err)
	}
}
