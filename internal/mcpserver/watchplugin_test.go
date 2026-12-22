package mcpserver

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/pluginmanager"
)

// approvedPlugin builds a repository plugin into m's directory and
// approves it.
func approvedPlugin(t *testing.T, m pluginmanager.Manager, id string) {
	t.Helper()
	pkg := filepath.Join(m.Dir, id)
	if err := os.Mkdir(pkg, 0700); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-o", filepath.Join(pkg, "plugin"), ".")
	build.Dir = "../../plugins/" + id
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	payload, err := os.ReadFile(filepath.Join(pkg, "plugin"))
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile("../../plugins/" + id + "/manifest.template.json")
	if err != nil {
		t.Fatal(err)
	}
	r := strings.NewReplacer("__VERSION__", "1.0.0-beta", "__PLATFORM__", runtime.GOOS+"/"+runtime.GOARCH, "__EXECUTABLE__", "plugin", "__SHA256__", fmt.Sprintf("%x", sha256.Sum256(payload)))
	if err := os.WriteFile(filepath.Join(pkg, "manifest.json"), []byte(r.Replace(string(manifest))), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.SetEnabled(id, true); err != nil {
		t.Fatal(err)
	}
}

// watch_add takes an approved detector plugin and checks its parameters
// against the plugin's input schema.
func TestWatchAddPluginDetector(t *testing.T) {
	isolateData(t)
	at := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	m := pluginmanager.Manager{Dir: t.TempDir(), Core: "1.4.0-beta", Policy: filepath.Join(t.TempDir(), "plugins.json")}
	approvedPlugin(t, m, "tier-ladder-detector")
	cs := connect(t, newFake(), Options{WatchWrite: true, Plugins: m, Version: m.Core, Now: func() time.Time { return at }})
	for bad, want := range map[string]map[string]any{
		"unknown plugin": {"instrument": "OP-USDT", "detectors": []string{"plugin:nope"}},
		"watch.params.step_pct (maximum)": {"instrument": "OP-USDT", "detectors": []string{"plugin:tier-ladder-detector"},
			"plugin_params": map[string]any{"tier-ladder-detector": map[string]any{"step_pct": 80}}},
		"not a plugin detector of the entry": {"instrument": "OP-USDT", "detectors": []string{"big-move"},
			"plugin_params": map[string]any{"tier-ladder-detector": map[string]any{}}},
	} {
		if _, msg := call[WatchAddResult](t, cs, "watch_add", want); !strings.Contains(msg, bad) {
			t.Errorf("%s: %q", bad, msg)
		}
	}
	added, msg := call[WatchAddResult](t, cs, "watch_add", map[string]any{"instrument": "OP-USDT", "id": "op-ladder",
		"detectors": []string{"big-move", "plugin:tier-ladder-detector@action"}, "plugin_params": map[string]any{"tier-ladder-detector": map[string]any{"step_pct": 2, "tiers": 6}}})
	if msg != "" || added.Entry.Detectors[1] != "plugin:tier-ladder-detector@action" || added.Entry.PluginParams["tier-ladder-detector"]["tiers"] != float64(6) {
		t.Fatalf("%+v %s", added, msg)
	}
	list, msg := call[WatchListResult](t, cs, "watch_list", map[string]any{})
	if msg != "" || len(list.Entries) != 1 || list.Entries[0].PluginParams["tier-ladder-detector"]["step_pct"] != float64(2) {
		t.Fatalf("%+v %s", list, msg)
	}
	// Without a plugin directory, a plugin detector is refused.
	plain := connect(t, newFake(), Options{WatchWrite: true, Now: func() time.Time { return at }})
	if _, msg := call[WatchAddResult](t, plain, "watch_add", map[string]any{"instrument": "OP-USDT", "detectors": []string{"plugin:tier-ladder-detector"}}); msg == "" {
		t.Fatal("accepted without plugins")
	}
}
