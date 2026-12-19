package dashboard

import (
	"encoding/xml"
	"okx-mcp/internal/history"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chart.svg")
	line := history.Timeline{Version: 1, Account: "offline", EquityInput: history.EquityInput{Samples: []history.Sample{{At: 1, Value: "10"}}}}
	if err := WriteChart(path, line); err != nil {
		t.Fatal(err)
	}
	if err := WriteChart(path, line); !os.IsExist(err) {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || xml.Unmarshal(b, new(struct{})) != nil || strings.Contains(string(b), "NaN") || strings.Count(string(b), "<polyline") != 2 {
		t.Fatal(string(b), err)
	}
}
