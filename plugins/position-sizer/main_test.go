package main

import (
	"encoding/json"
	"fmt"
	"testing"
)

func position() object {
	return object{"instrument": "BTC-USDT-SWAP", "side": "long", "entry": json.Number("9"), "stop": json.Number("8"),
		"account_size": json.Number("100"), "lot_size": json.Number("0.25"), "fee_pct": json.Number("0"),
		"contract_value": json.Number("0.04"), "maint_margin_rate": json.Number("0")}
}

func TestLiquidation(t *testing.T) {
	for side, stop := range map[string]string{"short": "10", "long": "8"} {
		for _, lev := range []string{"8.99", "9", "9.01"} {
			p := position()
			p["side"], p["stop"], p["leverage"] = side, json.Number(stop), json.Number(lev)
			r, err := analyze(p)
			if err != nil || (r["order_template"] != nil) != (lev == "8.99") || r["max_leverage_before_stop"] != 9.0 {
				t.Fatal(side, lev, r, err)
			}
		}
	}
}

func TestRiskInMillionths(t *testing.T) {
	for side, stop := range map[string]int{"short": 104, "long": 96} {
		for _, bps := range []int{0, 5, 10} {
			for _, cap := range []int{10, 100, 200} {
				for _, margin := range []int{0, 1, 14, 25} {
					p := position()
					p["entry"], p["stop"], p["side"] = json.Number("100"), json.Number(fmt.Sprint(stop)), side
					p["fee_pct"] = json.Number(fmt.Sprintf("%.2f", float64(bps)/100))
					p["max_position_pct"], p["available_margin"], p["leverage"] = json.Number(fmt.Sprint(cap)), json.Number(fmt.Sprint(margin)), json.Number("2")
					r, err := analyze(p)
					lots := min(1000000/(40000+(100+stop)*bps), cap, 2*margin)
					if err != nil || r["size"] != fmt.Sprint(float64(lots)/4) || (r["order_template"] != nil) != (lots > 0) {
						t.Fatal(p, lots, r, err)
					}
				}
			}
		}
	}
}

func TestBadParameters(t *testing.T) {
	for key, value := range (object{"leverage": true, "entry": "9", "atr": json.Number("1"), "instrument": "BTC-USD-SWAP", "max_position_pct": json.Number("0"), "fee_pct": json.Number("5")}) {
		p := position()
		p[key] = value
		if _, err := analyze(p); err == nil {
			t.Fatal(key, value)
		}
	}
}
