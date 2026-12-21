// Command trade-performance-coach reviews supplied evidence without any side effects.
package main

import (
	"maps"
	"regexp"
	"strings"
	"time"

	"github.com/atam84/okx-mcp/sdk/go"
)

const id = "trade-performance-coach"

func (r *record) journal() string {
	parts := []string{}
	journal := section(r.raw, "journal")
	post := section(r.raw, "postmortem")
	for _, v := range []any{journal["reflection"], journal["notes"], post["notes"], post["root_cause_notes"], r.plan["thesis"], r.raw["summary"], journal["emotions"]} {
		if arr, ok := v.([]any); ok {
			for _, x := range arr {
				parts = append(parts, str(x))
			}
		} else if v != nil {
			parts = append(parts, str(v))
		}
	}
	return strings.ToLower(strings.Join(parts, "\n"))
}

func (r *record) patterns(breach bool, issues int) []message {
	text := r.journal()
	has := func(pattern string) bool { return regexp.MustCompile(pattern).MatchString(text) }
	tags := []message{}
	if r.actual["entry_before_confirmation"] == true || has(`didn'?t want to miss|fomo|chase|miss the move|moving fast|\bap(e|ed|ing) in|\bpump(ing|ed)?\b|\bto the moon\b`) {
		tag := maps.Clone(fomo)
		if strings.Contains(text, "fomo") {
			tag["confidence"] = "high"
		}
		tags = append(tags, tag)
	}
	if has(`revenge|make it back|win it back|get it back|after.*loss|\brekt\b`) {
		tags = append(tags, revenge)
	}
	if r.actual["premature_exit"] == true || has(`got scared|took it off early|couldn'?t hold`) {
		tags = append(tags, premature)
	}
	if has(`easy money|can'?t lose|sure thing|increased size after win`) {
		tags = append(tags, overconfidence)
	}
	if r.moved() {
		tags = append(tags, stopMoved)
	}
	risk, limit := r.risk()
	if risk == nil || limit == nil {
		tags = append(tags, unknownSize)
	} else if risk.value.Cmp(limit.value) > 0 {
		tags = append(tags, evidence(creep, risk.text, limit.text))
	}
	if breach {
		tags = append(tags, leverageBreach)
	} else if has(`\b[1-9]\d{1,2}x\b|max(imum)? leverage|\ball[- ]in\b`) {
		tags = append(tags, leverageMention)
	}
	if r.actual["hesitated"] == true || has(`hesitat|froze|missed my entry`) {
		tags = append(tags, hesitation)
	}
	if issues >= 3 {
		tags = append(tags, drift)
	}
	if len(tags) == 0 {
		tags = append(tags, noPattern)
	}
	return tags
}

func rules(tags map[string]bool, verdict string, missed bool) []message {
	rows := []message{}
	for _, item := range []struct {
		active   bool
		template message
	}{
		{tags["size_creep"], capRule}, {tags["unknown_size_discipline"], recordRule},
		{tags["fomo_entry"], entryRule}, {tags["revenge_trade"] || verdict == "COOL_DOWN", pauseRule},
		{tags["stop_moved"], stopRule}, {tags["overleverage"], leverageRule}, {missed, gateRule},
	} {
		if item.active {
			rows = append(rows, item.template)
		}
	}
	// Only a clean review may keep the rules unchanged. Otherwise the reason
	// would deny the violation reported by overall_verdict.
	if len(rows) == 0 && verdict == "OK" {
		rows = append(rows, keepRule)
	} else if len(rows) == 0 {
		rows = append(rows, reviewRule)
	}
	return rows
}

type severity struct{ critical, warnings int }

func counts(rows []message) severity {
	var s severity
	for _, row := range rows {
		switch row["severity"] {
		case "critical":
			s.critical++
		case "warning":
			s.warnings++
		}
	}
	return s
}
func (s severity) score() int { return max(0, 100-30*s.critical-15*s.warnings) }

func (r *record) summary(critical, tags map[string]bool, quality int) object {
	regime := critical["market_regime_gate"]
	gate := critical["pre_trade_gate"] || critical["circuit_breaker"]
	size := tags["size_creep"] || tags["unknown_size_discipline"] || critical["leverage"]
	root := str(section(r.raw, "postmortem")["root_cause"])
	if root == "" {
		switch {
		case size:
			root = "risk_sizing"
		case gate:
			root = "rule_violation"
		case critical["setup_confirmation"] || critical["stop_change_rule"]:
			root = "execution"
		case regime:
			root = "market_environment"
		default:
			root = "unknown"
		}
	}
	other := []string{}
	if regime {
		other = append(other, "market_environment")
	}
	if size {
		other = append(other, "risk_sizing")
	}
	if gate {
		other = append(other, "rule_violation")
	}
	if tags["fomo_entry"] || tags["revenge_trade"] || tags["stop_moved"] || tags["overleverage"] {
		other = append(other, "behavior_pattern")
	}
	confidence := "medium"
	if quality < 60 {
		confidence = "low"
	} else if quality >= 85 {
		confidence = "high"
	}
	outcome := str(r.raw["outcome"])
	if outcome == "" {
		outcome = "unknown"
		if v, ok := section(r.raw, "summary")["outcome"]; ok {
			outcome = str(v)
		}
	}
	summary := object{"outcome": outcome, "primary_root_cause": root, "secondary_root_causes": other, "confidence": confidence}
	if r.showDirection {
		summary["direction"] = r.direction
	}
	return summary
}

func analyze(in input) (object, error) {
	r, err := readRecord(in.Record)
	if err != nil {
		return nil, err
	}
	process, notes, execution := r.process(), r.notes(), r.execution()
	p, n, e := counts(process), counts(notes), counts(execution)
	critical := map[string]bool{}
	missed := false
	for _, row := range process {
		key := row["rule"]
		if row["severity"] == "critical" {
			critical[key] = true
		}
		if (key == "pre_trade_gate" || key == "circuit_breaker") && row["status"] == "missed" {
			missed = true
		}
	}
	for _, row := range notes {
		if row["severity"] == "critical" {
			critical[row["topic"]] = true
		}
	}
	patterns := r.patterns(critical["leverage"], p.critical+p.warnings)
	tags := map[string]bool{}
	questions := []string{}
	for _, tag := range patterns {
		tags[tag["tag"]] = true
		if len(questions) < 4 {
			questions = append(questions, tag["reflection_question"])
		}
	}
	verdict := "OK"
	switch total := p.critical + n.critical + e.critical; {
	case total >= 2 || r.losses >= 4 || tags["revenge_trade"] && r.losses >= 2:
		verdict = "COOL_DOWN"
	case total >= 1:
		verdict = "RULE_VIOLATION"
	case p.warnings+n.warnings+e.warnings > 0:
		verdict = "REVIEW_REQUIRED"
	}
	quality := 40
	for _, value := range []any{r.plan["risk_r"], r.actual["risk_r"], section(r.raw, "risk_plan")["max_risk_per_trade_r"], section(r.raw, "postmortem")["root_cause"], section(r.raw, "journal")["reflection"]} {
		if value != nil {
			quality += 12
		}
	}
	kind := str(r.raw["review_type"])
	if kind == "" {
		kind = "single_trade"
	}
	return object{"schema_version": 1, "review_type": kind, "review_id": r.reviewID,
		"generated_at": time.Now().UTC().Format(time.RFC3339Nano), "source_records": []string{},
		"overall_verdict": verdict, "summary": r.summary(critical, tags, quality),
		"scores":                     object{"process_score": p.score(), "risk_score": n.score(), "execution_score": e.score(), "review_quality_score": quality},
		"process_adherence_findings": process, "risk_manager_notes": notes, "execution_quality_assessment": execution,
		"behavioral_pattern_tags": patterns, "next_session_operating_rules": rules(tags, verdict, missed),
		"coach_questions": questions, "human_decision_gate": object{
			"question":        "Do you accept these temporary operating rules, modify them, defer the decision, or journal this review only?",
			"allowed_actions": []string{"accept_rules", "modify_rules", "defer", "journal_only"}, "default_action": "journal_only"},
		"disclaimer": disclaimer}, nil
}
func main() { plugin.Main(id, analyze) }
