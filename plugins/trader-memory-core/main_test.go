package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/atam84/okx-mcp/sdk/go"
	"github.com/atam84/okx-mcp/sdk/go/plugintest"
)

func example(t *testing.T) object {
	t.Helper()
	var m struct{ Example struct{ Thesis object } }
	if err := json.Unmarshal(manifest, &m); err != nil {
		t.Fatal(err)
	}
	return m.Example.Thesis
}

func request(t *testing.T, row object) input {
	t.Helper()
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	return input{Thesis: raw}
}
func TestSchema(t *testing.T) {
	var m struct {
		Input struct{ Properties struct{ Thesis object } } `json:"input_schema"`
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		t.Fatal(err)
	}
	row := example(t)
	if _, err := analyze(request(t, row)); err != nil {
		t.Fatal(err)
	}
	plugintest.Check(t, id, analyze, request(t, row), output{true, row["thesis_id"].(string)})
	for _, field := range m.Input.Properties.Thesis["required"].([]any) {
		bad := example(t)
		delete(bad, field.(string))
		if _, err := analyze(request(t, bad)); err == nil {
			t.Fatal(field)
		}
	}
}
func TestInvalid(t *testing.T) {
	for field, value := range (object{"status": "ACTIVE", "status_history": []any{}, "created_at": "2026-12-01T00:00:00", "ticker": "  ", "monitoring": object{"next_review_date": "2026-02-29"}, "position": object{"direction": "SHORT"}, "origin": object{"skill": "manual", "output_file": "unused", "raw_provenance": object{"direction": "Short position"}}}) {
		row := example(t)
		row[field] = value
		if _, err := analyze(request(t, row)); err == nil {
			t.Fatal(field)
		}
	}
}

// The history order and identifier format are stated, and violations name
// their field (B07).
func TestNamedErrors(t *testing.T) {
	for _, c := range []struct {
		field string
		value any
		want  plugin.FieldError
	}{
		{"status_history", []any{object{"status": "ENTRY_READY", "at": "2026-12-01T00:00:00Z", "reason": "skip"}}, plugin.FieldError{Field: "thesis.status_history[0].status", Rule: "must_start_with_idea"}},
		{"status", "ENTRY_READY", plugin.FieldError{Field: "thesis.status", Rule: "last_history_status_differs"}},
		{"ticker", " ", plugin.FieldError{Field: "thesis.ticker", Rule: "required"}},
		{"monitoring", object{"next_review_date": "2026-02-29"}, plugin.FieldError{Field: "thesis.monitoring.next_review_date", Rule: "date_required"}},
	} {
		row := example(t)
		row[c.field] = c.value
		var got plugin.FieldError
		if _, err := analyze(request(t, row)); !errors.As(err, &got) || got != c.want {
			t.Fatal(c.field, err)
		}
	}
	var m struct {
		Input struct{ Properties struct{ Thesis object } } `json:"input_schema"`
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		t.Fatal(err)
	}
	props := m.Input.Properties.Thesis["properties"].(object)
	if !strings.Contains(props["thesis_id"].(object)["description"].(string), "4 lowercase hex") || !strings.Contains(props["status_history"].(object)["description"].(string), "starting with IDEA") {
		t.Fatal("undocumented rules")
	}
}
