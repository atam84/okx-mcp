package main

import (
	"encoding/json"
	"testing"
)

func TestHalfEven(t *testing.T) {
	m := object{}
	for k := range weights {
		m[k] = json.Number("3")
	}
	for s, want := range map[string]float64{"3.02": 3, "3.06": 3.02} {
		m["evidence_strength"] = json.Number(s)
		got, err := score(m)
		if err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	m["novelty"] = true
	if _, err := score(m); err == nil {
		t.Fatal("boolean score")
	}
}
func TestExtraction(t *testing.T) {
	d := object{"market": "crypto", "strategy_context": object{"summary": "s", "strategy_name": "test"}, "market_context": object{"summary": "s"}, "objective": object{"goal": "g", "focus_area": "f"}, "constraints": object{"risk_constraints": []any{}, "execution_constraints": []any{}}}
	out, e := analyze(d)
	if e != nil || out["ranked"] != nil || obj(out["evidence"])["market"] != "crypto" {
		t.Fatal(out, e)
	}
	for _, v := range []any{nil, []any{}, []any{object{}}} {
		d["hypotheses"] = v
		if _, e := analyze(d); e == nil {
			t.Fatal("invalid cards")
		}
	}
}
