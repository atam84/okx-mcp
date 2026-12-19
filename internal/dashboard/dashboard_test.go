package dashboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"okx-mcp/internal/simulation"
)

func TestStandaloneExport(t *testing.T) {
	input, err := os.Open("../../examples/backtest/up.json")
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	scenario, err := simulation.DecodeBacktest(input)
	if err != nil {
		t.Fatal(err)
	}
	report, err := simulation.RunBacktest(scenario)
	if err != nil {
		t.Fatal(err)
	}
	report.Alerts = []simulation.Alert{{Reason: "halt", Note: "</script><script>alert('bad')</script>"}}
	path := filepath.Join(t.TempDir(), "report.html")
	if err := Write(path, report); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, simulation.BacktestReport{}); !os.IsExist(err) {
		t.Fatalf("expected exclusive creation, got %v", err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	for _, part := range []string{"Portefeuille fictif", "default-src 'none'", "1.596202", `\u003c/script\u003e`} {
		if !strings.Contains(html, part) {
			t.Errorf("missing %q", part)
		}
	}
	if strings.Count(html, "</script>") != 1 {
		t.Error("note escaped the script context")
	}
}
