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
