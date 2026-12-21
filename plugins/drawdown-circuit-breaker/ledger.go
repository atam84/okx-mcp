package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/atam84/okx-mcp/sdk/go"
)

type object = map[string]any

func number(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	return f, err == nil && !math.IsInf(f, 0) && !math.IsNaN(f)
}

func exact(f float64) *big.Rat {
	r, _ := new(big.Rat).SetString(strconv.FormatFloat(f, 'g', -1, 64))
	return r
}
func decimal(r *big.Rat) float64 { v, _ := r.Float64(); return v }

func timestamp(v any, endOfDay bool) (time.Time, bool) {
	s, _ := v.(string)
	s = strings.TrimSpace(s)
	if len(s) == 10 {
		t, err := time.Parse(time.DateOnly, s)
		if endOfDay {
			t = t.AddDate(0, 0, 1).Add(-time.Microsecond)
		}
		return t, err == nil && t.Year() >= 1
	}
	s = strings.Replace(s, " ", "T", 1)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05", "2006-01-02T15:04"} {
		if t, err := time.Parse(layout, s); err == nil && t.Year() > 0 && t.UTC().Year() > 0 && t.UTC().Year() < 10000 {
			return t.UTC().Truncate(time.Microsecond), true
		}
	}
	return time.Time{}, false
}
func iso(t time.Time) string {
	layout := "2006-01-02T15:04:05"
	if t.Nanosecond() != 0 {
		layout += ".000000"
	}
	return t.UTC().Format(layout + "-07:00")
}

type event struct {
	at     time.Time
	pnl    float64
	ticker string
}
type ledger struct {
	entries, closes            []event
	warnings, terminalWarnings []string
}

func terminal(status string) bool { return status == "CLOSED" || status == "INVALIDATED" }
func valid(status string) bool {
	return terminal(status) || status == "IDEA" || status == "ENTRY_READY" || status == "ACTIVE" || status == "PARTIALLY_CLOSED"
}
func leg(e object) bool {
	if e["status"] == "PARTIALLY_CLOSED" {
		return true
	}
	for _, key := range []string{"shares_sold", "quantity_sold", "price", "proceeds"} {
		if _, ok := e[key]; ok {
			return true
		}
	}
	return false
}

// validate names the first rejected field, so the caller can repair one row
// instead of guessing why the whole batch failed.
func validate(i int, t object, seen map[string]bool) error {
	id, _ := t["thesis_id"].(string)
	id = strings.TrimSpace(id)
	ticker, _ := t["ticker"].(string)
	status, _ := t["status"].(string)
	history, ok := t["status_history"].([]any)
	_, reserved := t["_source_path"]
	switch {
	case id == "":
		return plugin.Invalid("required", "theses[%d].thesis_id", i)
	case seen[id]:
		return plugin.Invalid("duplicate", "theses[%d].thesis_id", i)
	case reserved:
		return plugin.Invalid("reserved_field", "theses[%d]._source_path", i)
	case strings.TrimSpace(ticker) == "":
		return plugin.Invalid("required", "theses[%d].ticker", i)
	case !valid(status):
		return plugin.Invalid("unknown_status", "theses[%d].status", i)
	case !ok:
		return plugin.Invalid("array_required", "theses[%d].status_history", i)
	}
	seen[id] = true
	if status == "IDEA" || status == "ENTRY_READY" {
		return nil
	}
	last := ""
	hasLeg := false
	for j, raw := range history {
		row, _ := raw.(object)
		last, _ = row["status"].(string)
		if _, ok := timestamp(row["at"], false); !ok {
			return plugin.Invalid("timestamp_required", "theses[%d].status_history[%d].at", i, j)
		}
		if !valid(last) {
			return plugin.Invalid("unknown_status", "theses[%d].status_history[%d].status", i, j)
		}
		if _, ok := number(row["realized_pnl"]); ok && leg(row) {
			hasLeg = true
		}
	}
	if last != status {
		return plugin.Invalid("last_status_mismatch", "theses[%d].status_history", i)
	}
	if !terminal(status) {
		entry, _ := t["entry"].(object)
		_, price := number(entry["actual_price"])
		_, date := timestamp(entry["actual_date"], false)
		position, _ := t["position"].(object)
		switch {
		case !date:
			return plugin.Invalid("timestamp_required", "theses[%d].entry.actual_date", i)
		case !price:
			return plugin.Invalid("number_required", "theses[%d].entry.actual_price", i)
		case status == "PARTIALLY_CLOSED" && !hasLeg:
			return plugin.Invalid("partial_close_leg_required", "theses[%d].status_history", i)
		case status == "PARTIALLY_CLOSED" && len(position) == 0:
			return plugin.Invalid("required", "theses[%d].position", i)
		}
	}
	return nil
}

// Keep partial realizations separate from the terminal outcome used for streaks.
func (l *ledger) collect(t object, asOf time.Time) {
	id := t["thesis_id"].(string)
	ticker := t["ticker"].(string)
	var closed time.Time
	var rows []event
	total := new(big.Rat)
	invalid := false
	warn := func(message string) { invalid = true; l.warnings = append(l.warnings, message) }
	for _, raw := range t["status_history"].([]any) {
		e, ok := raw.(object)
		if !ok {
			warn("Skipped malformed status_history event for " + id + ": expected object")
			continue
		}
		at, dated := timestamp(e["at"], false)
		status, _ := e["status"].(string)
		if terminal(status) {
			closed = at
		}
		if dated && at.After(asOf) {
			continue
		}
		v, has := e["realized_pnl"]
		if !has {
			if leg(e) {
				warn("Skipped malformed status_history event for " + id + ": ledger-shaped event missing realized_pnl")
			}
			continue
		}
		pnl, ok := number(v)
		if !ok {
			warn("Skipped realized_pnl event for " + id + ": realized_pnl must be an int or float")
			continue
		}
		if !dated {
			warn("Skipped realized_pnl event for " + id + ": expected non-empty datetime string")
			continue
		}
		rows = append(rows, event{at, pnl, ticker})
		total.Add(total, exact(pnl))
	}
	if math.IsInf(decimal(total), 0) {
		warn("Skipped realized_pnl ledger for " + id + ": aggregate is non-finite")
		rows = nil
	}
	l.entries = append(l.entries, rows...)
	if !terminal(t["status"].(string)) {
		return
	}
	exit, _ := t["exit"].(object)
	if v := exit["actual_date"]; v != nil && v != "" {
		var ok bool
		closed, ok = timestamp(v, false)
		if !ok {
			closed = time.Time{}
		}
	}
	if closed.After(asOf) {
		return
	}
	outcome, _ := t["outcome"].(object)
	v := outcome["pnl_dollars"]
	pnl, ok := number(v)
	switch {
	case v == nil:
		l.terminalWarnings = append(l.terminalWarnings, "Skipped terminal thesis with missing pnl_dollars: "+id)
	case closed.IsZero():
		l.terminalWarnings = append(l.terminalWarnings, "Skipped terminal thesis without valid exit date: "+id)
	case !ok:
		l.terminalWarnings = append(l.terminalWarnings, "Skipped terminal thesis with invalid pnl: "+id+": pnl_dollars must be an int or float")
	default:
		l.closes = append(l.closes, event{closed, pnl, ticker})
	}
	if v == nil {
		return
	}
	switch {
	case !ok:
		warn("Skipped outcome.pnl_dollars for " + id + ": outcome.pnl_dollars must be an int or float")
	case len(rows) > 0:
		delta := new(big.Rat).Sub(total, exact(pnl))
		if delta.Abs(delta).Cmp(big.NewRat(1, 100)) >= 0 {
			warn(fmt.Sprintf("Ledger/outcome P&L mismatch for %s: ledger=%.2f, outcome=%.2f; using ledger entries", id, decimal(total), pnl))
		}
	case invalid:
		warn("Could not infer missing realized_pnl from outcome.pnl_dollars for " + id + ": malformed ledger history")
	case closed.IsZero():
		warn("Could not infer missing realized_pnl from outcome.pnl_dollars for " + id + ": no valid terminal date")
	default:
		l.entries = append(l.entries, event{closed, pnl, ticker})
		l.warnings = append(l.warnings, fmt.Sprintf("Inferred missing realized_pnl from outcome.pnl_dollars for %s: %.2f", id, pnl))
	}
}
