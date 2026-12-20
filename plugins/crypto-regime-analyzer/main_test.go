package main

import (
	"encoding/json"
	"testing"

	"github.com/atam84/okx-mcp/sdk/go/plugintest"
)

func TestCoverage(t *testing.T) {
	keys := []string{"btc_trend", "alt_breadth", "dominance", "funding", "drawdown_vol", "momentum_thrust"}
	for mask := range 64 {
		in := input{Components: map[string]map[string]any{}}
		count, total := 0, 0
		for i, key := range keys {
			if mask&(1<<i) == 0 {
				continue
			}
			total += []int{25, 20, 15, 15, 15, 10}[i]
			count++
			in.Components[key] = map[string]any{"data_available": true, "score": json.Number("79.95")}
		}
		r, err := analyze(in)
		if err != nil || r.Available != count || r.Weight != float64(total)/100 {
			t.Fatalf("mask %d: %+v %v", mask, r, err)
		}
		if count < 4 || total < 65 {
			if r.Score != nil || r.Zone != "UNKNOWN" || len(r.Effective) != 0 {
				t.Fatal(mask)
			}
		} else if r.Score == nil || *r.Score != 80 || r.Zone != "RISK_ON" || len(r.Effective) != count {
			t.Fatal(mask)
		}
	}
}

func TestProtocol(t *testing.T) {
	plugintest.Check(t, id, analyze, input{Components: map[string]map[string]any{}}, output{
		Total: 6, Zone: "UNKNOWN", Effective: map[string]float64{},
		Guidance: "Insufficient component coverage for a regime classification (0/6 components, 0% model weight)"})
	for _, v := range []any{true, "40", nil, json.Number("101")} {
		if _, err := analyze(input{Components: map[string]map[string]any{"funding": {"data_available": true, "score": v}}}); err == nil {
			t.Fatal(v)
		}
	}
}
