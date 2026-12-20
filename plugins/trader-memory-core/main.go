// Command trader-memory-core validates one supplied thesis without persistence.
package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"regexp"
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

var invalid = errors.New("invalid thesis")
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

func chronology(t object) bool {
	created, c := timestamp(t["created_at"])
	updated, u := timestamp(t["updated_at"])
	if !c || !u || updated.Before(created) {
		return false
	}
	for _, key := range []string{"entry", "exit"} {
		if v := section(t, key)["actual_date"]; v != nil {
			if _, ok := timestamp(v); !ok {
				return false
			}
		}
	}
	dates := []any{section(t, "monitoring")["next_review_date"], section(t, "monitoring")["last_review_date"]}
	linked, _ := t["linked_reports"].([]any)
	for _, item := range linked {
		dates = append(dates, item.(object)["date"])
	}
	for _, raw := range dates {
		if raw == nil {
			continue
		}
		text, _ := raw.(string)
		if d, err := time.Parse(time.DateOnly, text); err != nil || d.Year() == 0 {
			return false
		}
	}
	allowed := map[string][]string{
		"": {"IDEA"}, "IDEA": {"ENTRY_READY", "INVALIDATED"}, "ENTRY_READY": {"ACTIVE", "INVALIDATED"},
		"ACTIVE": {"PARTIALLY_CLOSED", "CLOSED", "INVALIDATED"}, "PARTIALLY_CLOSED": {"PARTIALLY_CLOSED", "CLOSED", "INVALIDATED"},
	}
	var previous time.Time
	last := ""
	for _, item := range t["status_history"].([]any) {
		row := item.(object)
		at, ok := timestamp(row["at"])
		if !ok || at.Before(previous) {
			return false
		}
		found := false
		for _, status := range allowed[last] {
			if status == row["status"] {
				found = true
				break
			}
		}
		if !found {
			return false
		}
		last = row["status"].(string)
		previous = at
	}
	return last == t["status"]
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

func lifecycle(t object) bool {
	pos, entry, exit := section(t, "position"), section(t, "entry"), section(t, "exit")
	perp := pos["asset_type"] == "perpetual"
	contract := perp || pos["asset_type"] == "futures" || pos["quantity_unit"] == "contracts"
	qty, has := pos["shares"].(float64)
	rem, balance := pos["shares_remaining"].(float64)
	if contract {
		qty, has = pos["quantity"].(float64)
		rem, balance = pos["quantity_remaining"].(float64)
		mult, _ := pos["multiplier"].(float64)
		currency := section(pos, "contract_spec")["currency"]
		if !has || !balance || mult <= 0 || pos["direction"] == nil {
			return false
		}
		if currency != "USD" && !(perp && (currency == "USDT" || currency == "USDC")) {
			return false
		}
	} else if pos["direction"] == "SHORT" || manualShort(section(t, "origin")) {
		return false
	}
	if has && (qty > 1e12 || rem > qty) {
		return false
	}
	switch t["status"] {
	case "ACTIVE", "PARTIALLY_CLOSED":
		if entry["actual_price"] == nil || entry["actual_date"] == nil {
			return false
		}
		if t["status"] == "PARTIALLY_CLOSED" {
			return rem > 0 && rem < qty
		}
		return !has || !balance || rem == qty
	case "CLOSED", "INVALIDATED":
		start, a := timestamp(entry["actual_date"])
		end, b := timestamp(exit["actual_date"])
		if a && b && end.Before(start) {
			return false
		}
		if t["status"] == "INVALIDATED" {
			return exit["exit_reason"] == nil || exit["exit_reason"] == "invalidated"
		}
		if !b || exit["actual_price"] == nil || rem != 0 {
			return false
		}
		switch exit["exit_reason"] {
		case "stop_hit", "target_hit", "time_stop", "invalidated", "manual":
			return true
		}
		return false
	}
	return true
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
	if strings.TrimSpace(t["ticker"].(string)) == "" || strings.TrimSpace(t["thesis_statement"].(string)) == "" || !chronology(t) || !lifecycle(t) {
		return output{}, invalid
	}
	return output{true, t["thesis_id"].(string)}, nil
}
func main() { plugin.Main(id, analyze) }
