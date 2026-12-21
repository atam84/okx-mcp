package main

import (
	"encoding/json"
	"errors"
	"github.com/atam84/okx-mcp/sdk/go"
	"maps"
	"math/big"
	"sort"
	"strconv"
	"strings"
)

const id = "trade-hypothesis-ideator"

type object = map[string]any

var invalid = errors.New("invalid crypto context or hypothesis")
var weights = map[string]int64{"evidence_strength": 25, "mechanism_clarity": 20, "feasibility": 20, "expected_payoff": 15, "novelty": 10, "test_efficiency": 10}

func obj(v any) object     { m, _ := v.(object); return m }
func trimmed(v any) string { s, _ := v.(string); return strings.TrimSpace(s) }
func list(m object, key string, optional bool) []string {
	raw, ok := m[key]
	if !ok && optional {
		return []string{}
	}
	values, ok := raw.([]any)
	if !ok {
		return nil
	}
	result := []string{}
	for _, v := range values {
		if trimmed(v) == "" {
			return nil
		}
		result = append(result, v.(string))
	}
	return result
}
func score(m object) (float64, error) {
	if len(m) != len(weights) {
		return 0, invalid
	}
	// Work in hundredths and round once, ties to the even cent.
	sum := new(big.Rat)
	for key, w := range weights {
		n, _ := m[key].(json.Number)
		v, err := n.Float64()
		if err != nil || v < 1 || v > 5 {
			return 0, invalid
		}
		x, _ := new(big.Rat).SetString(strconv.FormatFloat(v, 'g', -1, 64))
		sum.Add(sum, x.Mul(x, big.NewRat(w, 1)))
	}
	q, r := new(big.Int).QuoRem(sum.Num(), sum.Denom(), new(big.Int))
	cmp := r.Lsh(r, 1).Cmp(sum.Denom())
	if cmp > 0 || cmp == 0 && q.Bit(0) == 1 {
		q.Add(q, big.NewInt(1))
	}
	return float64(q.Int64()) / 100, nil
}
func rank(cards []any) ([]object, error) {
	if len(cards) < 1 || len(cards) > 5 {
		return nil, invalid
	}
	ids := map[string]bool{}
	ranked := []object{}
	for i, raw := range cards {
		c := obj(raw)
		for _, k := range fields {
			if _, ok := c[k]; !ok && k != "priority_score" {
				return nil, plugin.Invalid("required", "hypotheses[%d].%s", i, k)
			}
		}
		key := trimmed(c["hypothesis_id"])
		switch {
		case key == "":
			return nil, plugin.Invalid("required", "hypotheses[%d].hypothesis_id", i)
		case ids[key]:
			return nil, plugin.Invalid("duplicate", "hypotheses[%d].hypothesis_id", i)
		case len(list(c, "evidence_basis", false)) == 0:
			return nil, plugin.Invalid("non_empty_strings", "hypotheses[%d].evidence_basis", i)
		case len(list(c, "kill_criteria", false)) == 0:
			return nil, plugin.Invalid("non_empty_strings", "hypotheses[%d].kill_criteria", i)
		}
		ids[key] = true
		switch c["recommendation"] {
		case "pursue", "park", "reject":
		default:
			return nil, plugin.Invalid("pursue_park_or_reject", "hypotheses[%d].recommendation", i)
		}
		exp := obj(c["minimum_viable_experiment"])
		for _, k := range []string{"goal", "setup", "metrics", "sample_size", "duration"} {
			if _, ok := exp[k]; !ok {
				return nil, plugin.Invalid("required", "hypotheses[%d].minimum_viable_experiment.%s", i, k)
			}
		}
		priority, err := score(obj(c["score_components"]))
		if err != nil {
			return nil, plugin.Invalid("six_scores_from_1_to_5", "hypotheses[%d].score_components", i)
		}
		row := maps.Clone(c)
		row["priority_score"] = priority
		ranked = append(ranked, row)
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		return ranked[i]["priority_score"].(float64) > ranked[j]["priority_score"].(float64)
	})
	return ranked, nil
}
func analyze(data object) (object, error) {
	for key := range data {
		switch key {
		case "market", "objective", "strategy_context", "market_context", "constraints", "hypotheses":
		default:
			return nil, invalid
		}
	}
	objective, strategy, market, c := obj(data["objective"]), obj(data["strategy_context"]), obj(data["market_context"]), obj(data["constraints"])
	if data["market"] != "crypto" || trimmed(objective["goal"]) == "" || trimmed(objective["focus_area"]) == "" || trimmed(strategy["summary"]) == "" || trimmed(strategy["strategy_name"]) == "" || trimmed(market["summary"]) == "" {
		return nil, invalid
	}
	issues := list(strategy, "known_pain_points", true)
	tags, obs := list(market, "regime_tags", true), list(market, "observations", true)
	exec, risk := list(c, "execution_constraints", false), list(c, "risk_constraints", false)
	if issues == nil || tags == nil || obs == nil || exec == nil || risk == nil {
		return nil, invalid
	}
	result := object{"evidence": object{
		"market": "crypto", "market_structure": structure, "primary_issues": issues,
		"regime_characteristics": append(tags, obs...), "execution_constraints": append(exec, risk...),
		"winning_patterns": []string{}, "losing_patterns": []string{}, "available_features": []string{}, "rejected_directions": []string{},
	}}
	if raw, ok := data["hypotheses"]; ok {
		cards, _ := raw.([]any)
		ranked, err := rank(cards)
		if err != nil {
			return nil, err
		}
		result["ranked"] = ranked
	}
	return result, nil
}
func main() { plugin.Main(id, analyze) }
