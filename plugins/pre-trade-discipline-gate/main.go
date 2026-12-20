// Command pre-trade-discipline-gate checks a supplied checklist offline.
package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/atam84/okx-mcp/sdk/go"
)

const id = "pre-trade-discipline-gate"

type object = map[string]any
type input struct {
	Candidates []object `json:"candidates"`
	AsOf       string   `json:"as_of"`
}

var separators = regexp.MustCompile(`[^A-Z0-9]+`)
var decision = []string{"NO_ACTIONABLE_ORDERS", "REVIEW_REQUIRED", "NO_GO"}

func cutoff(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if len(s) == 10 {
		s += "T23:59:59.999999"
	}
	s = strings.Replace(s, " ", "T", 1)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05", "2006-01-02T15:04"} {
		if t, err := time.Parse(layout, s); err == nil && t.Year() > 0 && t.UTC().Year() > 0 && t.UTC().Year() < 10000 {
			at := t.UTC().Truncate(time.Microsecond)
			format := "2006-01-02T15:04:05"
			if at.Nanosecond() != 0 {
				format += ".000000"
			}
			return at.Format(format + "-07:00"), nil
		}
	}
	return "", errors.New("expected explicit date")
}

func evaluate(c object) (object, int, error) {
	symbol, ok := c["symbol"].(string)
	if !ok || strings.TrimSpace(symbol) == "" {
		return nil, 0, errors.New("missing symbol")
	}
	intent, _ := c["order_intent"].(string)
	if intent == "" {
		intent, _ = c["intent"].(string)
	}
	intent = strings.Trim(separators.ReplaceAllString(strings.ToUpper(intent), "_"), "_")
	var thesis any
	if x := c["thesis_id"]; x != nil && x != "" && x != false {
		thesis = fmt.Sprint(x)
	}
	answers := object{"notes": c["notes"]}
	checks := []struct{ key, reason string }{
		{"entry_in_written_plan", "entry is not confirmed in the written plan"},
		{"stop_predefined", "stop is not predefined"},
		{"size_within_plan", "size is not confirmed within plan"},
	}
	for _, check := range checks {
		answers[check.key] = c[check.key]
	}
	fields := []string{"planned_risk_dollars", "actual_risk_dollars"}
	risks := [2]*risk{}
	for i, key := range fields {
		risks[i] = parseRisk(c[key])
		answers[key] = nil
		if risks[i] != nil {
			answers[key] = c[key]
		}
	}
	reasons := []string{}
	rank := 1
	actionable := false
	switch intent {
	case "WATCHLIST", "DELAYED_EP_WATCH", "PEAD_HANDOFF", "IGNORE", "REJECTED":
		rank = 0
		reasons = append(reasons, "order_intent "+intent+" has no manual order to place")
	case "ENTRY_READY", "ACTIONABLE", "ACTIONABLE_DAY1", "MANUAL_ORDER":
		actionable = true
		for _, check := range checks {
			if c[check.key] != true {
				rank = 2
				reasons = append(reasons, check.reason)
			}
		}
		for i, key := range fields {
			if risks[i] == nil {
				reasons = append(reasons, key+" is required and must be a finite non-negative number")
			}
		}
		if risks[0] != nil && risks[1] != nil && risks[1].exceeds(risks[0]) {
			rank = 2
			reasons = append(reasons, "actual risk "+risks[1].text+" exceeds planned risk "+risks[0].text)
		}
		// Neither market reports nor trading authority are part of this interface.
		reasons = append(reasons, "market_regime artifact not provided", "circuit_breaker artifact not provided")
	default:
		label := intent
		if label == "" {
			label = "<missing>"
			intent = "UNKNOWN"
		}
		reasons = append(reasons, "order_intent "+label+" is unknown; review before acting")
	}
	return object{"symbol": strings.ToUpper(strings.TrimSpace(symbol)), "thesis_id": thesis,
		"order_intent": intent, "actionable": actionable, "decision": decision[rank], "reasons": reasons,
		"checklist_answers": answers, "link_status": "not_requested"}, rank, nil
}

func analyze(in input) (object, error) {
	at, err := cutoff(in.AsOf)
	if err != nil || len(in.Candidates) == 0 {
		return nil, errors.New("expected nonempty checklist and date")
	}
	rows := make([]object, 0, len(in.Candidates))
	rank, count := 0, 0
	for _, c := range in.Candidates {
		row, priority, err := evaluate(c)
		if err != nil {
			return nil, err
		}
		if row["actionable"] == true {
			count++
		}
		rows = append(rows, row)
		rank = max(rank, priority)
	}
	return object{
		"schema_version": "1.0", "generated_at": time.Now().UTC().Format(time.RFC3339Nano),
		"as_of": at, "calendar": "crypto", "overall_decision": decision[rank], "market_context": nil,
		"candidate_results": rows, "metrics": object{"candidates_total": len(rows), "actionable_candidates": count,
			"theses_scanned": 0, "revenge_window_hours": 24}, "inputs": object{"state_dir": nil,
			"market_regime_decision": nil, "circuit_breaker_decision": nil}, "warnings": []string{}, "rationale": "",
	}, nil
}
func main() { plugin.Main(id, analyze) }
