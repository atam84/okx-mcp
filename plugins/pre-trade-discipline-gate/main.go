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
	Candidates     []object `json:"candidates"`
	AsOf           string   `json:"as_of"`
	MarketRegime   object   `json:"market_regime,omitempty"`
	CircuitBreaker object   `json:"circuit_breaker,omitempty"`
}

var separators = regexp.MustCompile(`[^A-Z0-9]+`)

// saleID is an OKX order ID, as okx-mcp accepts it in closes.
var saleID = regexp.MustCompile(`^[0-9]{1,32}$`)

// Decisions in increasing severity, as in the original script.
const (
	goRank = iota
	noOrdersRank
	reviewRank
	noGoRank
)

var decision = []string{"GO", "NO_ACTIONABLE_ORDERS", "REVIEW_REQUIRED", "NO_GO"}

func token(v any) string {
	s, _ := v.(string)
	return strings.Trim(separators.ReplaceAllString(strings.ToUpper(strings.TrimSpace(s)), "_"), "_")
}

// parse reads an explicit time. A date alone means the end of that UTC day.
func parse(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if len(s) == 10 {
		s += "T23:59:59.999999"
	}
	s = strings.Replace(s, " ", "T", 1)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05", "2006-01-02T15:04"} {
		if t, err := time.Parse(layout, s); err == nil && t.Year() > 0 && t.UTC().Year() > 0 && t.UTC().Year() < 10000 {
			return t.UTC().Truncate(time.Microsecond), true
		}
	}
	return time.Time{}, false
}

func iso(at time.Time) string {
	format := "2006-01-02T15:04:05"
	if at.Nanosecond() != 0 {
		format += ".000000"
	}
	return at.Format(format + "-07:00")
}

type rule struct {
	rank   int
	reason string
}

const maxRegimeAge = 24 * time.Hour

// regime reads a crypto-regime-analyzer result with the time its inputs were
// observed. A defensive, unknown or stale regime asks for review.
func regime(r object, at time.Time) ([]rule, object) {
	if r == nil {
		return []rule{{reviewRank, "market_regime artifact not provided"}}, nil
	}
	zone := token(r["zone"])
	summary := object{"source": "crypto-regime-analyzer", "zone": nil}
	if zone != "" {
		summary["zone"] = zone
	}
	raw, _ := r["as_of"].(string)
	observed, ok := parse(raw)
	if !ok || len(strings.TrimSpace(raw)) == 10 {
		return []rule{{reviewRank, "market_regime has no as_of timestamp; supply the time its inputs were observed"}}, summary
	}
	summary["as_of"] = iso(observed)
	age := at.Sub(observed)
	summary["age_hours"] = float64(age.Round(36*time.Second)) / float64(time.Hour)
	switch {
	case age < -5*time.Minute:
		return []rule{{reviewRank, "market_regime (" + iso(observed) + ") is newer than the evaluation time (" + iso(at) + ")"}}, summary
	case age > maxRegimeAge:
		return []rule{{reviewRank, fmt.Sprintf("market_regime is %.1fh old (max 24h); rerun crypto-regime-analyzer", age.Hours())}}, summary
	}
	switch zone {
	case "RISK_ON", "NEUTRAL":
		return nil, summary
	case "RISK_OFF":
		return []rule{{reviewRank, "crypto regime is RISK_OFF (defensive conditions observed); review before adding risk"}}, summary
	case "UNKNOWN":
		return []rule{{reviewRank, "crypto regime is UNKNOWN (insufficient data); review before adding risk"}}, summary
	}
	label := zone
	if label == "" {
		label = "<missing>"
	}
	return []rule{{reviewRank, "crypto regime zone is unknown: " + label}}, summary
}

// breaker reads a drawdown-circuit-breaker result. Only a TRADING_ALLOWED
// result for the evaluation's UTC day lets an entry through.
func breaker(b object, at time.Time) ([]rule, any) {
	if b == nil {
		return []rule{{reviewRank, "circuit_breaker artifact not provided"}}, nil
	}
	var state string
	for _, key := range []string{"recommendation", "decision", "status"} {
		if b[key] != nil {
			state = token(b[key])
			break
		}
	}
	switch state {
	case "":
		return []rule{{reviewRank, "circuit_breaker artifact has no recommendation field"}}, nil
	case "COOLDOWN", "HALTED", "TRADING_HALTED":
		return []rule{{noGoRank, "circuit_breaker recommendation is " + state}}, state
	case "TRADING_ALLOWED":
	default:
		return []rule{{reviewRank, "circuit_breaker recommendation is unknown: " + state}}, state
	}
	day := at.Format(time.DateOnly)
	if d, _ := b["as_of_date"].(string); d != day {
		if d == "" {
			d = "<missing>"
		}
		return []rule{{reviewRank, "circuit_breaker as_of_date " + d + " is not the evaluation day " + day + "; rerun drawdown-circuit-breaker"}}, state
	}
	return nil, state
}

func evaluate(c object, external []rule) (object, int, error) {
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
	// A buy that closes an executed sale names it instead of a stop. The
	// core checks the sale and bounds the buys by its net proceeds (S02).
	var closes any
	badCloses := false
	if raw, present := c["closes"]; present && raw != nil && raw != "" {
		text, _ := raw.(string)
		if text = strings.TrimSpace(text); saleID.MatchString(text) {
			closes = text
		} else {
			badCloses = true
		}
	}
	if _, present := c["closes"]; present {
		answers["closes"] = c["closes"]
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
	rank := reviewRank
	raise := func(r int, reason string) {
		rank = max(rank, r)
		reasons = append(reasons, reason)
	}
	actionable := false
	switch intent {
	case "WATCHLIST", "DELAYED_EP_WATCH", "PEAD_HANDOFF", "IGNORE", "REJECTED":
		rank = noOrdersRank
		reasons = append(reasons, "order_intent "+intent+" has no manual order to place")
	case "ENTRY_READY", "ACTIONABLE", "ACTIONABLE_DAY1", "MANUAL_ORDER":
		actionable = true
		rank = goRank
		for _, check := range checks {
			if check.key == "stop_predefined" && closes != nil {
				continue
			}
			if c[check.key] != true {
				raise(noGoRank, check.reason)
			}
		}
		if badCloses {
			raise(noGoRank, "closes is not the OKX order ID of a sale")
		}
		for i, key := range fields {
			if risks[i] == nil {
				raise(reviewRank, key+" is required and must be a finite non-negative number")
			}
		}
		if risks[0] != nil && risks[1] != nil && risks[1].exceeds(risks[0]) {
			raise(noGoRank, "actual risk "+risks[1].text+" exceeds planned risk "+risks[0].text)
		}
		// GO needs a fresh regime and a same-day breaker. The result stays
		// advisory: the core applies its own plan and risk checks to orders.
		for _, r := range external {
			raise(r.rank, r.reason)
		}
	default:
		label := intent
		if label == "" {
			label = "<missing>"
			intent = "UNKNOWN"
		}
		reasons = append(reasons, "order_intent "+label+" is unknown; review before acting")
	}
	out := object{"symbol": strings.ToUpper(strings.TrimSpace(symbol)), "thesis_id": thesis,
		"order_intent": intent, "actionable": actionable, "decision": decision[rank], "reasons": reasons,
		"checklist_answers": answers, "link_status": "not_requested"}
	if closes != nil {
		out["closes"] = closes // present only for a closing buy, keeping reference outputs unchanged
	}
	return out, rank, nil
}

func analyze(in input) (object, error) {
	at, ok := parse(in.AsOf)
	if !ok {
		return nil, plugin.Invalid("date_required", "as_of")
	}
	if len(in.Candidates) == 0 {
		return nil, plugin.Invalid("non_empty", "candidates")
	}
	regimeRules, context := regime(in.MarketRegime, at)
	breakerRules, state := breaker(in.CircuitBreaker, at)
	external := append(regimeRules, breakerRules...)
	rows := make([]object, 0, len(in.Candidates))
	ranks := make([]int, 0, len(in.Candidates))
	count := 0
	for i, c := range in.Candidates {
		row, priority, err := evaluate(c, external)
		if err != nil {
			return nil, plugin.Invalid("required", "candidates[%d].symbol", i)
		}
		if row["actionable"] == true {
			count++
		}
		rows = append(rows, row)
		ranks = append(ranks, priority)
	}
	// Watchlist rows do not lower the decision for actionable candidates.
	rank := goRank
	for i, r := range ranks {
		if count > 0 && rows[i]["actionable"] != true && r == noOrdersRank {
			continue
		}
		rank = max(rank, r)
	}
	if count == 0 {
		rank = max(rank, noOrdersRank)
	}
	var zone any
	if context != nil {
		zone = context["zone"]
	}
	return object{
		"schema_version": "1.0", "generated_at": time.Now().UTC().Format(time.RFC3339Nano),
		"as_of": iso(at), "calendar": "crypto", "overall_decision": decision[rank], "market_context": context,
		"candidate_results": rows, "metrics": object{"candidates_total": len(rows), "actionable_candidates": count,
			"theses_scanned": 0, "revenge_window_hours": 24}, "inputs": object{"state_dir": nil,
			"market_regime_decision": zone, "circuit_breaker_decision": state}, "warnings": []string{}, "rationale": "",
	}, nil
}
func main() { plugin.Main(id, analyze) }
