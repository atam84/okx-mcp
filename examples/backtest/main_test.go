package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"okx-mcp/internal/simulation"
)

func TestScenarios(t *testing.T) {
	for name, days := range map[string]int{"model": 128, "dashboard": 14} {
		t.Run(name, func(t *testing.T) {
			data, err := json.Marshal(generate(name))
			if err != nil {
				t.Fatal(err)
			}
			in, err := simulation.DecodeBacktest(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			report, err := simulation.RunBacktest(in)
			if err != nil {
				t.Fatal(err)
			}
			if len(report.Daily) != days || len(report.Attempts) != days {
				t.Fatalf("got %d days and %d attempts", len(report.Daily), len(report.Attempts))
			}
			if name == "dashboard" && len(report.Alerts) != 3 {
				t.Fatalf("alerts: %v", report.Alerts)
			}
			if name == "model" && (report.Model == nil || len(report.Model.Predictions) != 32) {
				t.Fatal("expected 32 out-of-sample predictions")
			}
		})
	}
}
