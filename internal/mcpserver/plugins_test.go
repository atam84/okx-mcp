package mcpserver

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"okx-mcp/internal/pluginmanager"
)

func TestPluginDiscoveryAndExecution(t *testing.T) {
	dir := t.TempDir()
	m := pluginmanager.Manager{Dir: dir, Core: "1.0.0-beta", Policy: filepath.Join(t.TempDir(), "plugins.json")}
	ex := newFake()
	cs := connect(t, ex, Options{Plugins: m, Version: m.Core})
	list := func(name string) pluginmanager.Catalog {
		t.Helper()
		result, msg := call[pluginmanager.Catalog](t, cs, name, nil)
		if msg != "" {
			t.Fatal(msg)
		}
		return result
	}
	if len(list("list_plugins").Plugins) != 0 {
		t.Fatal("not empty")
	}
	id := map[string]any{"id": "probe"}
	args := map[string]any{"id": "probe", "data": map[string]any{"mode": "sample"}}
	path := filepath.Join(dir, "private-directory")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(path, "probe.exe")
	if out, err := exec.Command("go", "build", "-o", bin, "../pluginmanager/testdata/probe.go").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	b, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	schema := map[string]any{"type": "object"}
	p := pluginmanager.Manifest{ID: "probe", Name: "Demo", Version: "0.1.0", Description: "Example", Language: "Go", Protocol: "1.0", CoreMin: m.Core, CoreMax: "2.0.0", Platform: runtime.GOOS + "/" + runtime.GOARCH, Executable: "probe.exe", SHA256: fmt.Sprintf("%x", sha256.Sum256(b)), Permissions: []string{}, InputSchema: schema, OutputSchema: schema, Example: args["data"].(map[string]any)}
	write := func() {
		raw, _ := json.Marshal(p)
		if err := os.WriteFile(filepath.Join(path, "manifest.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	if err := os.WriteFile(filepath.Join(path, "SKILL.md"), []byte("Demo help"), 0600); err != nil {
		t.Fatal(err)
	}
	if len(list("list_plugins").Plugins) != 0 {
		t.Fatal("unexpected reload")
	}
	if got := list("refresh_plugins"); len(got.Plugins) != 1 || got.Plugins[0].Directory != "" || got.Plugins[0].Status != "Disabled" {
		t.Fatal(got)
	}
	fresh := connect(t, ex, Options{Plugins: m})
	if got, msg := call[pluginmanager.Manifest](t, fresh, "get_plugin_info", id); msg != "" || got.ID != "probe" || got.Language != "Go" {
		t.Fatal(got, msg)
	}
	if got, msg := call[pluginHelp](t, cs, "get_plugin_help", id); msg != "" || got.Documentation != "Demo help" || got.Example["mode"] != "sample" {
		t.Fatal(got, msg)
	}
	if got, msg := call[pluginSchemas](t, cs, "get_plugin_schema", id); msg != "" || got.Input["type"] != "object" || got.Output["type"] != "object" {
		t.Fatal(got, msg)
	}
	if _, msg := call[pluginHelp](t, cs, "get_plugin_help", map[string]any{"id": "../probe"}); msg == "" {
		t.Fatal("path accepted")
	}
	denied := func() {
		t.Helper()
		if _, msg := call[pluginResult](t, cs, "run_plugin", args); msg == "" || strings.Contains(msg, dir) {
			t.Fatal("expected safe refusal", msg)
		}
	}
	denied()
	if err := m.SetEnabled("probe", true); err != nil {
		t.Fatal(err)
	}
	denied()
	list("refresh_plugins")
	if got, msg := call[pluginResult](t, cs, "run_plugin", args); msg != "" || got.Result["value"] != "sample" {
		t.Fatal(got, msg)
	}
	p.Version = "1.0.0"
	write()
	if err := m.SetEnabled("probe", true); err != nil {
		t.Fatal(err)
	}
	denied()
	list("refresh_plugins")
	if err := m.SetEnabled("probe", false); err != nil {
		t.Fatal(err)
	}
	denied()
	if len(ex.calls) > 0 {
		t.Fatal(ex.calls)
	}
}
