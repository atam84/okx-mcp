package main

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/atam84/okx-mcp/sdk/go"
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

// priority_score is recomputed, so it may be omitted. Other missing fields are
// named (B07).
func TestCardFields(t *testing.T) {
	card := object{"hypothesis_id": "h1", "title": "t", "thesis": "t", "problem_target": "p", "mechanism": "m", "evidence_basis": []any{"e"},
		"proposed_rule_changes": []any{object{"component": "entry_logic", "change": "c"}}, "expected_impact": "i", "key_risks": []any{}, "kill_criteria": []any{"k"},
		"minimum_viable_experiment": object{"goal": "g", "setup": "s", "metrics": []any{"m"}, "sample_size": "60 trades", "duration": "3 weeks"},
		"score_components":          object{}, "recommendation": "pursue", "rationale": "r", "confidence": "low", "assumptions": []any{}, "dependencies": []any{}}
	for k := range weights {
		card["score_components"].(object)[k] = json.Number("4")
	}
	d := object{"market": "crypto", "strategy_context": object{"summary": "s", "strategy_name": "test"}, "market_context": object{"summary": "s"}, "objective": object{"goal": "g", "focus_area": "f"}, "constraints": object{"risk_constraints": []any{}, "execution_constraints": []any{}}, "hypotheses": []any{card}}
	out, err := analyze(d)
	if err != nil || out["ranked"].([]object)[0]["priority_score"] != 4.0 {
		t.Fatal(out, err)
	}
	delete(card, "title")
	var field plugin.FieldError
	if _, err := analyze(d); !errors.As(err, &field) || field.Field != "hypotheses[0].title" || field.Rule != "required" {
		t.Fatal(err)
	}
	card["title"] = "t"
	delete(card["minimum_viable_experiment"].(object), "duration")
	if _, err := analyze(d); !errors.As(err, &field) || field.Field != "hypotheses[0].minimum_viable_experiment.duration" {
		t.Fatal(err)
	}
}
