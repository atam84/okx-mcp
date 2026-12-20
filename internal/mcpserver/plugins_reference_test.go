package mcpserver

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"okx-mcp/internal/pluginmanager"
)

// Only build packages explicitly ported in this checkout. No user approval
// file, plugin installation or Python interpreter participates in this test.
func TestSkillReferenceGo(t *testing.T) {
	for _, tool := range []string{"bash", "sed", "sha256sum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("scripts/build-plugin.sh needs %s", tool)
		}
	}
	for _, name := range []string{
		"crypto-regime-analyzer",
		"drawdown-circuit-breaker",
		"position-sizer",
		"pre-trade-discipline-gate",
		"signal-postmortem",
		"technical-analyst",
		"trade-performance-coach",
		"trader-memory-core",
		"weekly-performance-digest",
		"backtest-expert",
		"residual-edge-analyzer",
		"strategy-pivot-designer",
		"trade-hypothesis-ideator",
	} {
		t.Run(name, func(t *testing.T) {
			m := pluginmanager.Manager{Dir: t.TempDir(), Core: "1.0.0-beta", Policy: filepath.Join(t.TempDir(), "policy", "plugins.json")}
			cmd := exec.CommandContext(t.Context(), "bash", "../../scripts/build-plugin.sh", name, m.Dir)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v", out, err)
			}
			catalog, err := m.Catalog()
			if err != nil {
				t.Fatal(err)
			}
			entry, err := catalog.Find(name)
			if err != nil || entry.Manifest == nil {
				t.Fatalf("manifest: %v", err)
			}
			for _, c := range skillReferences(t, name) {
				if c.ID == "catalog" && !reflect.DeepEqual(entry.Manifest.Example, c.Data) {
					t.Fatal("plugin example differs from catalog")
				}
			}
			if err := m.SetEnabled(name, true); err != nil {
				t.Fatal(err)
			}
			checkSkillReferences(t, name, func(ctx context.Context, data map[string]any) (map[string]any, error) {
				raw, err := json.Marshal(data)
				if err != nil {
					t.Fatal(err)
				}
				response, err := m.Run(ctx, name, raw)
				if err != nil {
					if !strings.HasPrefix(err.Error(), "invalid plugin input") && err.Error() != "plugin reported an application error" {
						t.Fatalf("unexpected transport or output failure: %v", err)
					}
					return nil, err
				}
				var result map[string]any
				if err := json.Unmarshal(response, &result); err != nil {
					t.Fatal(err)
				}
				return result, nil
			})
		})
	}
}
