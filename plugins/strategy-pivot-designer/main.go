package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/atam84/okx-mcp/sdk/go"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

const id = "strategy-pivot-designer"

type object = map[string]any
type input struct {
	History object `json:"history"`
}

var invalid = errors.New("invalid backtest history")

func obj(v any) object { m, _ := v.(object); return m }
func number(v any) float64 {
	n, ok := v.(json.Number)
	if ok {
		if f, e := n.Float64(); e == nil {
			return f
		}
	}
	return math.NaN()
}
func integer(v any) int {
	n, _ := v.(json.Number)
	x, e := n.Int64()
	if e != nil {
		return -1
	}
	return int(x)
}
func display(v any) string {
	if v == nil {
		return "None"
	}
	if n, ok := v.(json.Number); ok && strings.ContainsAny(n.String(), ".Ee") {
		f := number(n)
		if math.Abs(f) >= 1e16 || f != 0 && math.Abs(f) < 1e-4 {
			return strconv.FormatFloat(f, 'e', -1, 64)
		}
		s := strconv.FormatFloat(f, 'f', -1, 64)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return s
	}
	return fmt.Sprint(v)
}

type evaluation struct {
	raw, inputs, friction object
	scores                map[string]int
	total                 int
	flags, reasons        []string
}

func parse(raw object) (evaluation, error) {
	e := evaluation{raw: raw, inputs: obj(raw["inputs"]), friction: obj(raw["crypto_friction"]), scores: map[string]int{}, total: integer(raw["total_score"]), flags: []string{}, reasons: []string{}}
	dims, _ := raw["dimensions"].([]any)
	flags, _ := raw["red_flags"].([]any)
	if e.inputs == nil || dims == nil || flags == nil || e.total < 0 || e.total > 100 {
		return e, invalid
	}
	for _, d := range dims {
		name, _ := obj(d)["name"].(string)
		score := integer(obj(d)["score"])
		if _, dup := e.scores[name]; dup || strings.TrimSpace(name) == "" || score < 0 || score > 20 {
			return e, invalid
		}
		e.scores[name] = score
	}
	for _, f := range flags {
		s, ok := obj(f)["id"].(string)
		if !ok {
			return e, invalid
		}
		e.flags = append(e.flags, s)
	}
	if v, ok := e.inputs["slippage_tested"]; ok {
		if _, b := v.(bool); !b {
			return e, invalid
		}
	}
	if v, ok := e.inputs["max_drawdown_pct"]; ok {
		if dd := number(v); !(dd >= 0 && dd <= 100) {
			return e, invalid
		}
	}
	if v, ok := raw["expectancy"]; ok && math.IsNaN(number(v)) {
		return e, invalid
	}
	if v := raw["profit_factor"]; v != nil && !(number(v) >= 0) {
		return e, invalid
	}
	if v, ok := raw["blocking_reasons"]; ok {
		list, ok := v.([]any)
		if !ok {
			return e, invalid
		}
		for _, item := range list {
			s, ok := item.(string)
			if !ok {
				return e, invalid
			}
			e.reasons = append(e.reasons, s)
		}
	}
	if _, ok := raw["crypto_friction"]; ok && e.friction == nil {
		return e, invalid
	}
	if slices.Contains(e.reasons, "friction_sensitive") && (raw["expectancy"] == nil || e.friction == nil) {
		return e, invalid
	}
	return e, nil
}
func history(rows []any) ([]int, evaluation, error) {
	var last evaluation
	var scores []int
	var prev int
	var stamp time.Time
	for _, row := range rows {
		it := obj(row)
		if v, ok := it["iteration"]; ok {
			n := integer(v)
			if n <= prev {
				return nil, last, invalid
			}
			prev = n
		}
		if v, ok := it["timestamp"]; ok {
			s, _ := v.(string)
			s = strings.Replace(s, " ", "T", 1)
			d, err := time.Parse(time.RFC3339, s)
			if err != nil {
				d, err = time.Parse("2006-01-02T15:04Z07:00", s)
			}
			if err != nil || d.Year() < 1 || d.Before(stamp) {
				return nil, last, invalid
			}
			stamp = d
		}
		e, err := parse(obj(it["eval"]))
		if err != nil {
			return nil, last, err
		}
		scores = append(scores, e.total)
		last = e
	}
	return scores, last, nil
}
func (e evaluation) summary() object {
	s := object{"total_score": e.total, "dimension_scores": e.scores, "red_flag_ids": e.flags, "blocking_reasons": e.reasons, "max_drawdown_pct": e.inputs["max_drawdown_pct"], "slippage_tested": e.inputs["slippage_tested"]}
	for _, k := range []string{"verdict", "expectancy", "profit_factor", "profit_factor_status", "decision"} {
		s[k] = e.raw[k]
	}
	if m, _ := e.raw["market"].(string); m != "" {
		s["market"] = m
	}
	return s
}
func analyze(in input) (object, error) {
	sid, _ := in.History["strategy_id"].(string)
	rows, _ := in.History["iterations"].([]any)
	n := len(rows)
	if strings.TrimSpace(sid) == "" || n == 0 {
		return nil, invalid
	}
	scores, e, err := history(rows)
	if err != nil {
		return nil, err
	}
	triggers := []object{}
	fire := func(key, level string, evidence object, msg string) {
		triggers = append(triggers, object{"trigger": key, "severity": level, "evidence": evidence, "message": msg})
	}
	review := e.raw["decision"] == "NOT_EVALUABLE"
	if n >= 3 {
		recent := scores[n-3:]
		span := slices.Max(recent) - slices.Min(recent)
		if span < 3 {
			fire("improvement_plateau", "high", object{"last_k_scores": recent, "score_range": span, "threshold": 3}, fmt.Sprintf("3 consecutive iterations with <3-point score improvement (range: %d)", span))
		}
	}
	risk, hasRisk := e.scores["Risk Management"]
	if n >= 2 {
		robust, hasRobust := e.scores["Robustness"]
		expScore := e.scores["Expectancy"]
		if expScore >= 15 && risk >= 15 && hasRobust && robust < 10 && (slices.Contains(e.flags, "over_optimized") || slices.Contains(e.flags, "short_test_period")) {
			fire("overfitting_proxy", "medium", object{"expectancy_score": expScore, "risk_mgmt_score": risk, "robustness_score": robust, "red_flag_ids": e.flags}, "High in-sample scores with low robustness and curve-fitting red flags")
		}
		exp, pf := number(e.raw["expectancy"]), number(e.raw["profit_factor"])
		evidence := object{"expectancy": exp, "profit_factor": pf, "slippage_tested": true}
		switch {
		case math.IsNaN(pf):
			status, _ := e.raw["profit_factor_status"].(string)
			if status != "NO_LOSSES" {
				if status == "" {
					status = "UNKNOWN"
				}
				review = true
				fire("insufficient_profit_factor", "high", object{"profit_factor_status": status}, "Profit factor is undefined or overflowed; cost resilience cannot be assessed")
			}
		case slices.Contains(e.reasons, "friction_sensitive"):
			stressed := obj(e.friction["stressed_expectancy"])["1.5x"]
			evidence["friction_sensitive"] = true
			evidence["round_trip_cost_pct"] = e.friction["round_trip_cost_pct"]
			evidence["stressed_expectancy_1_5x"] = stressed
			fire("cost_defeat", "high", evidence, fmt.Sprintf("Edge does not survive 1.5x the modelled crypto friction (expectancy=%.3f, at 1.5x=%s)", exp, display(stressed)))
		case exp < .3 && pf < 1.3 && (e.inputs["slippage_tested"] == true || e.friction != nil):
			fire("cost_defeat", "medium", evidence, fmt.Sprintf("Edge too thin after costs (expectancy=%.3f, PF=%.2f)", exp, pf))
		}
	}
	var reasons []string
	dd := e.inputs["max_drawdown_pct"]
	if dd == nil {
		dd = json.Number("0")
	}
	if number(dd) > 35 {
		reasons = append(reasons, "max_drawdown_pct="+display(dd)+"% > 35%")
	}
	var score any
	if hasRisk {
		score = risk
		if risk <= 5 {
			reasons = append(reasons, fmt.Sprintf("Risk Management score=%d <= 5", risk))
		}
	}
	if len(reasons) > 0 {
		fire("tail_risk", "high", object{"max_drawdown_pct": dd, "risk_mgmt_score": score}, "Structural risk: "+strings.Join(reasons, "; "))
	}
	rec := "continue"
	switch {
	case review:
		rec = "review_required"
	case n >= 3 && e.total < 30 && scores[n-3] >= scores[n-2] && scores[n-2] >= e.total:
		rec = "abandon"
	case len(triggers) > 0:
		rec = "pivot"
	}
	return object{"strategy_id": sid, "stagnation_detected": rec == "pivot" || rec == "abandon", "triggers_fired": triggers, "iteration_count": n, "score_trajectory": scores, "latest_eval_summary": e.summary(), "recommendation": rec, "diagnosed_at_utc": time.Now().UTC().Format(time.RFC3339)}, nil
}
func main() { plugin.Main(id, analyze) }
