package main

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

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
	raw, err := os.ReadFile("../../skills/trader-memory-core/schemas/thesis.schema.json")
	var source object
	if err != nil || json.Unmarshal(raw, &source) != nil {
		t.Fatal("cannot read schema", err)
	}
	// A relative $id cannot be resolved inside an offline manifest.
	delete(source, "$id")
	if !reflect.DeepEqual(source, m.Input.Properties.Thesis) {
		t.Fatal("embedded schema differs from audited version", err)
	}
	row := example(t)
	if _, err := analyze(request(t, row)); err != nil {
		t.Fatal(err)
	}
	plugintest.Check(t, id, analyze, request(t, row), output{true, row["thesis_id"].(string)})
	for _, field := range source["required"].([]any) {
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
