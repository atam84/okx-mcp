// Command trader-memory-core validates one supplied thesis without persistence.
package main

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/atam84/okx-mcp/sdk/go"
	"github.com/google/jsonschema-go/jsonschema"
)

const id = "trader-memory-core"

//go:embed manifest.template.json
var manifest []byte

type object = map[string]any
type input struct {
	Thesis json.RawMessage `json:"thesis"`
}
type output struct {
	Valid bool   `json:"valid"`
	ID    string `json:"thesis_id"`
}

var stamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)
var words = regexp.MustCompile("[A-Z]+")

func timestamp(v any) (time.Time, bool) {
	s, _ := v.(string)
	if !stamp.MatchString(s) {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	return t.Truncate(time.Microsecond), err == nil && t.Year() > 0
}
func section(t object, k string) object { o, _ := t[k].(object); return o }

// chronology names the first field that breaks the timeline or the allowed
// status transitions.
func chronology(t object) error {
	created, c := timestamp(t["created_at"])
	updated, u := timestamp(t["updated_at"])
	switch {
	case !c:
		return plugin.Invalid("timestamp_with_zone_required", "thesis.created_at")
	case !u:
		return plugin.Invalid("timestamp_with_zone_required", "thesis.updated_at")
	case updated.Before(created):
		return plugin.Invalid("before_created_at", "thesis.updated_at")
	}
	for _, key := range []string{"entry", "exit"} {
		if v := section(t, key)["actual_date"]; v != nil {
			if _, ok := timestamp(v); !ok {
				return plugin.Invalid("timestamp_with_zone_required", "thesis.%s.actual_date", key)
			}
		}
	}
	date := func(raw any) bool {
		text, _ := raw.(string)
		d, err := time.Parse(time.DateOnly, text)
		return raw == nil || err == nil && d.Year() != 0
	}
	for _, key := range []string{"next_review_date", "last_review_date"} {
		if !date(section(t, "monitoring")[key]) {
			return plugin.Invalid("date_required", "thesis.monitoring.%s", key)
		}
	}
	linked, _ := t["linked_reports"].([]any)
	for i, item := range linked {
		if !date(item.(object)["date"]) {
			return plugin.Invalid("date_required", "thesis.linked_reports[%d].date", i)
		}
	}
	allowed := map[string][]string{
		"": {"IDEA"}, "IDEA": {"ENTRY_READY", "INVALIDATED"}, "ENTRY_READY": {"ACTIVE", "INVALIDATED"},
		"ACTIVE": {"PARTIALLY_CLOSED", "CLOSED", "INVALIDATED"}, "PARTIALLY_CLOSED": {"PARTIALLY_CLOSED", "CLOSED", "INVALIDATED"},
	}
	var previous time.Time
	last := ""
	for i, item := range t["status_history"].([]any) {
		row := item.(object)
		at, ok := timestamp(row["at"])
		if !ok {
			return plugin.Invalid("timestamp_with_zone_required", "thesis.status_history[%d].at", i)
		}
		if at.Before(previous) {
			return plugin.Invalid("before_previous_status", "thesis.status_history[%d].at", i)
		}
		if !slices.Contains(allowed[last], row["status"].(string)) {
			if i == 0 {
				return plugin.Invalid("must_start_with_idea", "thesis.status_history[0].status")
			}
			return plugin.Invalid("transition_not_allowed", "thesis.status_history[%d].status", i)
		}
		last = row["status"].(string)
		previous = at
	}
	if last != t["status"] {
		return plugin.Invalid("last_history_status_differs", "thesis.status")
	}
	return nil
}

func manualShort(origin object) bool {
	if origin["skill"] != "manual" {
		return false
	}
	label, _ := section(origin, "raw_provenance")["direction"].(string)
	tokens := words.FindAllString(strings.ToUpper(label), -1)
	for _, word := range tokens {
		switch word {
		case "SHORT", "SHORTED", "SHORTING", "SELLSHORT":
			return true
		}
	}
	return len(tokens) == 1 && tokens[0] == "SELL"
}

// lifecycle checks quantities and exits against the status and names the
// first inconsistent field.
func lifecycle(t object) error {
	pos, entry, exit := section(t, "position"), section(t, "entry"), section(t, "exit")
	perp := pos["asset_type"] == "perpetual"
	contract := perp || pos["asset_type"] == "futures" || pos["quantity_unit"] == "contracts"
	qtyKey, remKey := "shares", "shares_remaining"
	if contract {
		qtyKey, remKey = "quantity", "quantity_remaining"
	}
	qty, has := pos[qtyKey].(float64)
	rem, balance := pos[remKey].(float64)
	if contract {
		mult, _ := pos["multiplier"].(float64)
		currency := section(pos, "contract_spec")["currency"]
		switch {
		case !has:
			return plugin.Invalid("number_required", "thesis.position.quantity")
		case !balance:
			return plugin.Invalid("number_required", "thesis.position.quantity_remaining")
		case mult <= 0:
			return plugin.Invalid("positive_number", "thesis.position.multiplier")
		case pos["direction"] == nil:
			return plugin.Invalid("required", "thesis.position.direction")
		case currency != "USD" && !(perp && (currency == "USDT" || currency == "USDC")):
			return plugin.Invalid("usd_or_perpetual_usdt_usdc", "thesis.position.contract_spec.currency")
		}
	} else if pos["direction"] == "SHORT" {
		return plugin.Invalid("spot_cannot_be_short", "thesis.position.direction")
	} else if manualShort(section(t, "origin")) {
		return plugin.Invalid("spot_cannot_be_short", "thesis.origin.raw_provenance.direction")
	}
	if has && qty > 1e12 {
		return plugin.Invalid("too_large", "thesis.position.%s", qtyKey)
	}
	if has && rem > qty {
		return plugin.Invalid("exceeds_quantity", "thesis.position.%s", remKey)
	}
	switch t["status"] {
	case "ACTIVE", "PARTIALLY_CLOSED":
		switch {
		case entry["actual_price"] == nil:
			return plugin.Invalid("required_once_active", "thesis.entry.actual_price")
		case entry["actual_date"] == nil:
			return plugin.Invalid("required_once_active", "thesis.entry.actual_date")
		case t["status"] == "PARTIALLY_CLOSED" && !(rem > 0 && rem < qty):
			return plugin.Invalid("between_zero_and_quantity", "thesis.position.%s", remKey)
		case t["status"] == "ACTIVE" && has && balance && rem != qty:
			return plugin.Invalid("equals_quantity_while_active", "thesis.position.%s", remKey)
		}
	case "CLOSED", "INVALIDATED":
		start, a := timestamp(entry["actual_date"])
		end, b := timestamp(exit["actual_date"])
		if a && b && end.Before(start) {
			return plugin.Invalid("before_entry_date", "thesis.exit.actual_date")
		}
		if t["status"] == "INVALIDATED" {
			if exit["exit_reason"] != nil && exit["exit_reason"] != "invalidated" {
				return plugin.Invalid("invalidated_or_absent", "thesis.exit.exit_reason")
			}
			return nil
		}
		switch {
		case !b:
			return plugin.Invalid("timestamp_with_zone_required", "thesis.exit.actual_date")
		case exit["actual_price"] == nil:
			return plugin.Invalid("required_once_closed", "thesis.exit.actual_price")
		case rem != 0:
			return plugin.Invalid("zero_once_closed", "thesis.position.%s", remKey)
		}
		switch exit["exit_reason"] {
		case "stop_hit", "target_hit", "time_stop", "invalidated", "manual":
			return nil
		}
		return plugin.Invalid("unknown_exit_reason", "thesis.exit.exit_reason")
	}
	return nil
}

func analyze(in input) (output, error) {
	var m struct {
		Schema jsonschema.Schema `json:"input_schema"`
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		return output{}, err
	}
	schema, err := m.Schema.Properties["thesis"].Resolve(nil)
	if err != nil {
		return output{}, err
	}
	var t object
	if err := json.Unmarshal(in.Thesis, &t); err != nil {
		return output{}, err
	}
	if err := schema.Validate(t); err != nil {
		return output{}, err
	}
	if strings.TrimSpace(t["ticker"].(string)) == "" {
		return output{}, plugin.Invalid("required", "thesis.ticker")
	}
	if strings.TrimSpace(t["thesis_statement"].(string)) == "" {
		return output{}, plugin.Invalid("required", "thesis.thesis_statement")
	}
	if err := chronology(t); err != nil {
		return output{}, err
	}
	if err := lifecycle(t); err != nil {
		return output{}, err
	}
	return output{true, t["thesis_id"].(string)}, nil
}
func main() { plugin.Main(id, analyze) }
