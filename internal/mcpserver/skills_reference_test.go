package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// G00 snapshots are inputs to tests. Never refresh them from the code under test.
type skillReference struct {
	ID       string         `json:"id"`
	Data     map[string]any `json:"data"`
	Result   map[string]any `json:"result"`
	Rejected bool           `json:"rejected"`
}

func skillReferences(t *testing.T, name string) []skillReference {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "skills", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []skillReference
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

// Validate coverage even on machines without the Python checkout.
func TestSkillReferenceCatalog(t *testing.T) {
	var catalog []skillSpec
	if err := json.Unmarshal(skillCatalog, &catalog); err != nil {
		t.Fatal(err)
	}
	for _, spec := range catalog {
		t.Run(spec.Name, func(t *testing.T) {
			seen := map[string]bool{}
			var edge, rejection bool
			for _, c := range skillReferences(t, spec.Name) {
				if c.ID == "" || seen[c.ID] || c.Data == nil || c.Rejected != (c.Result == nil) {
					t.Fatalf("invalid or duplicate case %q", c.ID)
				}
				seen[c.ID] = true
				switch {
				case c.ID == "catalog":
					if c.Rejected || !reflect.DeepEqual(spec.Example, c.Data) {
						t.Fatal("reference differs from the catalog example")
					}
				case c.Rejected:
					rejection = true
				default:
					edge = true
				}
			}
			if !seen["catalog"] || !edge || !rejection {
				t.Fatal("expected catalog example, boundary case and rejection")
			}
		})
	}
}

func TestSkillReferencePython(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, ".venv")); os.IsNotExist(err) {
		t.Skip("requires requirements-skills.txt in .venv")
	}
	if err := CheckSkillsDir(root); err != nil {
		t.Fatal(err)
	}
	var catalog []skillSpec
	if err := json.Unmarshal(skillCatalog, &catalog); err != nil {
		t.Fatal(err)
	}
	for _, spec := range catalog {
		t.Run(spec.Name, func(t *testing.T) {
			checkSkillReferences(t, spec.Name, func(ctx context.Context, data map[string]any) (map[string]any, error) {
				out, err := runPython(ctx, root, skillInput{Name: spec.Name, Data: data})
				if err == nil && out.Name != spec.Name {
					t.Fatalf("wrong module %q", out.Name)
				}
				return out.Result, err
			})
		})
	}
}

// Native implementations can run the same cases without invoking Python.
// The callback returns the JSON representation of the result.
func checkSkillReferences(t *testing.T, name string, run func(context.Context, map[string]any) (map[string]any, error)) {
	t.Helper()
	for _, c := range skillReferences(t, name) {
		t.Run(c.ID, func(t *testing.T) {
			got, err := run(t.Context(), c.Data)
			if c.Rejected {
				if err == nil || got != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
					t.Fatalf("expected input rejection, got result=%v, err=%v", got, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := compareSkillValue(name, "", c.Result, got); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func executionTimestamp(name string) string {
	switch name {
	case "drawdown-circuit-breaker", "pre-trade-discipline-gate", "trade-performance-coach":
		return "generated_at"
	case "strategy-pivot-designer":
		return "diagnosed_at_utc"
	}
	return ""
}

// Only unrounded floating point calculations can vary with operation order.
// Durations, counts, decisions, thresholds and rounded quantities stay exact.
func approximateSkillField(name, path string) bool {
	if name == "backtest-expert" {
		return path == ".profit_factor"
	}
	if name != "residual-edge-analyzer" {
		return false
	}
	// These two objects are keyed by the supplied factor names.
	if strings.HasPrefix(path, ".loadings.") || strings.HasPrefix(path, ".vif.") {
		return true
	}
	switch path {
	case ".coefficients[].estimate", ".coefficients[].hac_standard_error", ".coefficients[].t_stat",
		".intercept",
		".r_squared", ".adjusted_r_squared", ".pivot_ratio", ".residuals[]", ".active_returns[]",
		".baseline_explained_returns[]", ".fitted_returns[]", ".residual_volatility_periodic",
		".lag_one_residual_autocorrelation", ".durbin_watson":
		return true
	}
	return false
}

func compareSkillValue(name, path string, want, got any) error {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok || len(g) != len(w) {
			return fmt.Errorf("%s: expected object with %d keys, got %T with %d keys", path, len(w), got, len(g))
		}
		for key, item := range w {
			value, ok := g[key]
			if !ok {
				return fmt.Errorf("%s: missing key %q", path, key)
			}
			if err := compareSkillValue(name, path+"."+key, item, value); err != nil {
				return err
			}
		}
		return nil
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return fmt.Errorf("%s: expected array of length %d, got %T of length %d", path, len(w), got, len(g))
		}
		for i, item := range w {
			if err := compareSkillValue(name, path+"[]", item, g[i]); err != nil {
				return fmt.Errorf("index %d: %w", i, err)
			}
		}
		return nil
	case string:
		if key := executionTimestamp(name); key != "" && path == "."+key {
			s, _ := got.(string)
			stamp, err := time.Parse(time.RFC3339Nano, s)
			_, offset := stamp.Zone()
			if w != "2026-12-01T00:00:00Z" || err != nil || offset != 0 {
				return fmt.Errorf("%s: invalid UTC timestamp or reference marker", path)
			}
			return nil
		}
	case float64:
		if g, ok := got.(float64); ok && approximateSkillField(name, path) &&
			math.Abs(g-w) <= 1e-12*math.Max(1, math.Abs(w)) {
			return nil
		}
	}
	if want != got {
		return fmt.Errorf("%s: want %#v, got %#v", path, want, got)
	}
	return nil
}

func TestSkillReferenceComparison(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		want, got  any
		match      bool
	}{
		{"backtest-expert", ".profit_factor", 2.0, 2.0 + 1e-13, true},
		{"residual-edge-analyzer", ".residuals", []any{0.0}, []any{1e-10}, false},
		{"residual-edge-analyzer", ".hac_lags", 2.0, 2.0 + 1e-13, false},
		{"position-sizer", ".size", "0.010", "0.01", false},
		{"drawdown-circuit-breaker", ".triggered_rules[].threshold", 1.0, 1.0 + 1e-13, false},
		{"drawdown-circuit-breaker", ".generated_at", "2026-12-01T00:00:00Z", "2026-12-02T01:00:00+01:00", false},
		{"trade-performance-coach", ".generated_at", "2026-12-01T00:00:00Z", "invalid", false},
		{"strategy-pivot-designer", ".diagnosed_at_utc", "2026-12-01T00:00:00Z", "2026-12-02T00:00:00Z", true},
		{"pre-trade-discipline-gate", ".as_of", "2026-12-01T00:00:00Z", "2026-12-02T00:00:00Z", false},
		{"crypto-regime-analyzer", "", map[string]any{"score": nil}, map[string]any{"other": nil}, false},
	} {
		err := compareSkillValue(tc.name, tc.path, tc.want, tc.got)
		if (err == nil) != tc.match {
			t.Errorf("%s%s: expected match=%t, got %v", tc.name, tc.path, tc.match, err)
		}
	}
}
