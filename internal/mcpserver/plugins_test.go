package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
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
	p, write := installProbe(t, m, "probe")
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
	if _, msg := call[skillOutput](t, cs, "run_skill", map[string]any{"name": "probe", "data": p.Example}); !strings.Contains(msg, "unknown skill") {
		t.Fatal("non-catalog plugin accepted", msg)
	}
	if list, msg := call[skillList](t, cs, "list_skills", nil); msg != "" || list.Configured {
		t.Fatal("non-skill incorrectly marked configured", msg)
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

func installProbe(t *testing.T, m pluginmanager.Manager, name string) (*pluginmanager.Manifest, func()) {
	t.Helper()
	path := filepath.Join(m.Dir, "private-directory")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(path, "probe.exe")
	if out, err := exec.Command("go", "build", "-ldflags", "-X main.expectedID="+name, "-o", bin, "../pluginmanager/testdata/probe.go").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	b, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	schema := map[string]any{"type": "object"}
	p := pluginmanager.Manifest{ID: name, Name: "Demo", Version: "0.1.0", Description: "Example", Language: "Go", Protocol: "1.0", CoreMin: m.Core, CoreMax: "2.0.0", Platform: runtime.GOOS + "/" + runtime.GOARCH, Executable: "probe.exe", SHA256: fmt.Sprintf("%x", sha256.Sum256(b)), Permissions: []string{}, InputSchema: schema, OutputSchema: schema, Example: map[string]any{"mode": "sample"}}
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

	return &p, write
}

func TestSkillPluginBridge(t *testing.T) {
	const name = "weekly-performance-digest"
	m := pluginmanager.Manager{Dir: t.TempDir(), Core: "1.0.0-beta", Policy: filepath.Join(t.TempDir(), "plugins.json")}
	p, write := installProbe(t, m, name)
	ex := newFake()
	cs := connect(t, ex, Options{Plugins: m})
	configured := func(want bool) {
		t.Helper()
		list, msg := call[skillList](t, cs, "list_skills", nil)
		if msg != "" || list.Configured != want || len(list.Skills) != 13 {
			t.Fatal(msg, list.Configured)
		}
	}
	refresh := func() {
		t.Helper()
		if _, msg := call[pluginmanager.Catalog](t, cs, "refresh_plugins", nil); msg != "" {
			t.Fatal(msg)
		}
	}
	args := func(mode string) map[string]any {
		return map[string]any{"name": name, "data": map[string]any{"mode": mode}}
	}
	run := func(mode string, success bool) {
		t.Helper()
		got, msg := call[skillOutput](t, cs, "run_skill", args(mode))
		if success {
			if msg != "" || got.Name != name || got.Result["value"] != mode {
				t.Fatal(got, msg)
			}
		} else if msg == "" || got.Result != nil || strings.Contains(msg, m.Dir) || strings.Contains(msg, "private-diagnostic") {
			t.Fatal("expected masked failure", msg)
		}
	}
	configured(false)
	run("sample", false)
	if err := m.SetEnabled(name, true); err != nil {
		t.Fatal(err)
	}
	run("sample", false)
	refresh()
	configured(true)
	run("sample", true)
	for _, mode := range []string{"overflow", "fail", strings.Repeat("x", 256<<10)} {
		run(mode, false)
	}
	if _, msg := call[skillOutput](t, cs, "run_skill", map[string]any{"name": "position-sizer", "data": map[string]any{}}); msg == "" {
		t.Fatal("missing plugin")
	}
	// An active skill excludes both a second skill and a direct plugin call.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		cs.CallTool(ctx, &mcp.CallToolParams{Name: "run_skill", Arguments: args("sleep")})
	}()
	waitLock := func(want bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			if _, err := os.Stat(m.Policy + ".lock"); (err == nil) == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("runner lock state", want)
	}
	waitLock(true)
	run("sample", false)
	if _, msg := call[pluginResult](t, cs, "run_plugin", map[string]any{"id": name, "data": p.Example}); msg == "" {
		t.Fatal("concurrent plugin")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("cancel ignored")
	}
	waitLock(false)
	run("released", true)
	if !testing.Short() {
		start := time.Now()
		run("sleep", false)
		if elapsed := time.Since(start); elapsed < 9*time.Second || elapsed > 15*time.Second {
			t.Fatal("default timeout", elapsed)
		}
	}
	p.TimeoutMS = 500
	write()
	if err := m.SetEnabled(name, true); err != nil {
		t.Fatal(err)
	}
	run("stale", false)
	refresh()
	run("sleep", false)
	run("updated", true)
	if err := m.SetEnabled(name, false); err != nil {
		t.Fatal(err)
	}
	run("revoked", false)
	refresh()
	configured(false)
	if len(ex.calls) != 0 {
		t.Fatal(ex.calls)
	}
}
