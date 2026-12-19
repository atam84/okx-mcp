package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillsCatalog(t *testing.T) {
	cs := connect(t, newFake(), Options{})
	list, msg := call[skillList](t, cs, "list_skills", map[string]any{})
	if msg != "" || list.Configured || len(list.Skills) != 13 {
		t.Fatal(msg, len(list.Skills))
	}
	seen := map[string]bool{}
	for _, s := range list.Skills {
		if seen[s.Name] || s.Output == "" || len(s.Example) == 0 || s.Inputs == "" {
			t.Fatal(s)
		}
		seen[s.Name] = true
	}
	for name, want := range map[string]string{"../../test": "unknown skill", "position-sizer": "execution is off"} {
		if _, msg := call[skillOutput](t, cs, "run_skill", map[string]any{"name": name, "data": map[string]any{}}); !strings.Contains(msg, want) {
			t.Fatal(msg)
		}
	}
	if CheckSkillsDir(".") == nil || CheckSkillsDir(t.TempDir()) == nil {
		t.Fatal("missing checkout accepted")
	}
	var out boundedResult
	if _, err := out.Write(make([]byte, 1<<20+1)); err == nil {
		t.Fatal("output limit")
	}
}
func TestSkillsRoundTrip(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, ".venv")); os.IsNotExist(err) {
		t.Skip("requires requirements-skills.txt in .venv")
	}
	if err := CheckSkillsDir(root); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OKX_API_KEY", "test-sentinel")
	ex := newFake()
	cs := connect(t, ex, Options{SkillsDir: root})
	list, msg := call[skillList](t, cs, "list_skills", map[string]any{})
	if msg != "" || !list.Configured || len(list.Skills) != 13 {
		t.Fatal(msg)
	}
	keys := map[string]string{"crypto-regime-analyzer": "zone", "drawdown-circuit-breaker": "recommendation", "position-sizer": "size", "pre-trade-discipline-gate": "overall_decision", "signal-postmortem": "metrics", "technical-analyst": "verdict", "trade-performance-coach": "overall_verdict", "trader-memory-core": "valid", "weekly-performance-digest": "summary", "backtest-expert": "total_score", "residual-edge-analyzer": "coefficients", "strategy-pivot-designer": "triggers_fired", "trade-hypothesis-ideator": "evidence"}
	for _, s := range list.Skills {
		out, msg := call[skillOutput](t, cs, "run_skill", map[string]any{"name": s.Name, "data": s.Example})
		if _, ok := out.Result[keys[s.Name]]; !ok || msg != "" || out.Name != s.Name {
			t.Errorf("%s: %s", s.Name, msg)
		}
	}
	for _, data := range []map[string]any{{"path": "../secrets.json"}, {"name": strings.Repeat("x", 262145)}} {
		if _, msg := call[skillOutput](t, cs, "run_skill", map[string]any{"name": "position-sizer", "data": data}); msg == "" || strings.Contains(msg, "secrets") || strings.Contains(msg, "test-sentinel") {
			t.Fatal(msg)
		}
	}
	if len(ex.calls) != 0 {
		t.Fatal(ex.calls)
	}
}
