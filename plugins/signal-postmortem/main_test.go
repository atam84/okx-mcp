package main

import (
	"encoding/json"
	"testing"

	"github.com/atam84/okx-mcp/sdk/go/plugintest"
)

type row = map[string]any

func observation(outcome, dir, v string) row {
	return row{"source_skill": "s", "outcome_category": outcome, "predicted_direction": dir, "realized_returns": row{"5d": json.Number(v)}}
}

func TestMetrics(t *testing.T) {
	rows := []row{
		observation("TRUE_POSITIVE", "short", "-0.03"),
		observation("FALSE_POSITIVE", "LONG", "-0.02"),
		observation("FALSE_POSITIVE_SEVERE", "SHORT", "0.06"),
		observation("REGIME_MISMATCH", "LONG", "-0.08"),
		observation("NEUTRAL", "LONG", "0"),
	}
	want := metrics{Total: 5, True: 1, False: 2, Severe: 1, Mismatch: 1, Neutral: 1, Accuracy: 1.0 / 3, FalseRate: 0.4, Price: -0.014, Signal: -0.026}
	plugintest.Check(t, id, analyze, input{rows}, output{map[string]metrics{"s": want}})
	var permute func(int)
	permute = func(i int) {
		if i == len(rows) {
			got, err := analyze(input{rows})
			if err != nil || got.Metrics["s"] != want {
				t.Fatal(got, err)
			}
			return
		}
		for j := i; j < len(rows); j++ {
			rows[i], rows[j] = rows[j], rows[i]
			permute(i + 1)
			rows[i], rows[j] = rows[j], rows[i]
		}
	}
	permute(0)
}
func TestMissingReturnIsNotZero(t *testing.T) {
	valid := observation("NEUTRAL", "LONG", "0")
	for _, v := range []any{false, nil, "0"} {
		bad := observation("NEUTRAL", "LONG", "0")
		bad["realized_returns"] = row{"5d": v}
		if out, err := analyze(input{[]row{valid, bad}}); err == nil || out.Metrics != nil {
			t.Fatal(v)
		}
	}
}

// Severe false positives are a documented subset of false_positive (B10).
func TestSevereIsSubset(t *testing.T) {
	row := func(category string) map[string]any {
		return map[string]any{"source_skill": "F", "predicted_direction": "LONG", "outcome_category": category, "realized_returns": map[string]any{"5d": json.Number("-0.05")}}
	}
	out, err := analyze(input{[]map[string]any{row("FALSE_POSITIVE_SEVERE"), row("FALSE_POSITIVE_SEVERE"), row("FALSE_POSITIVE_SEVERE"), row("FALSE_POSITIVE")}})
	m := out.Metrics["F"]
	if err != nil || m.False != 4 || m.Severe != 3 || m.FalseRate != 1 || m.Accuracy != 0 {
		t.Fatal(m, err)
	}
}
