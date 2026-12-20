package pluginmanager

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func manager(t *testing.T) Manager {
	t.Helper()
	return Manager{Dir: t.TempDir(), Core: "1.0.0-beta", Policy: filepath.Join(t.TempDir(), "config", "plugins.json")}
}

func writeManifest(t *testing.T, dir string, m Manifest) {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRunLocalPlugin(t *testing.T) {
	m := manager(t)
	const id = "probe"
	dir := filepath.Join(m.Dir, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := sample()
	p.ID = id
	p.Platform = runtime.GOOS + "/" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		p.Executable += ".exe"
	}
	path := filepath.Join(dir, p.Executable)
	if out, err := exec.Command("go", "build", "-o", path, "./testdata/probe.go").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p.SHA256 = fmt.Sprintf("%x", sha256.Sum256(payload))
	p.TimeoutMS = 1000
	p.Example = map[string]any{"mode": "example"}
	schema := func(key string) map[string]any {
		return map[string]any{
			"type": "object", "required": []string{key}, "properties": map[string]any{key: map[string]string{"type": "string"}}, "additionalProperties": false,
		}
	}
	p.InputSchema, p.OutputSchema = schema("mode"), schema("value")
	writeManifest(t, dir, p)
	t.Setenv("OKX_API_KEY", "private-diagnostic")
	t.Setenv("OKX_CONFIG_DIR", "private-diagnostic")
	ctx := t.Context()
	if _, err := m.Test(ctx, id); err == nil {
		t.Fatal("implicit execution")
	}
	if err := m.SetEnabled(id, true); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(m.Policy); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0600 {
		t.Fatal(st, err)
	}
	if out, err := m.Test(ctx, id); err != nil || string(out) != `{"value":"example"}` {
		t.Fatal(string(out), err)
	}
	if out, err := m.Run(ctx, id, []byte(`{"mode":"custom"}`)); err != nil || string(out) != `{"value":"custom"}` {
		t.Fatal(string(out), err)
	}
	for input, want := range map[string]string{
		`{}`: "invalid plugin input", `{"mode":"a","mode":"b"}`: "invalid plugin input", `{"mode":1}`: "invalid plugin input",
		`{"mode":"fail"}`: "execution failed", `{"mode":"invalid"}`: "output schema", `{"mode":"overflow"}`: "1 MiB", strings.Repeat("x", MaxInput+1): "256 KiB",
	} {
		out, err := m.Run(ctx, id, []byte(input))
		if out != nil || err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "private-diagnostic") {
			t.Fatalf("expected %q, got %s, %v", want, out, err)
		}
	}
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := m.Run(short, id, []byte(`{"mode":"sleep"}`)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if _, err := m.Run(ctx, id, []byte(`{"mode":"sleep"}`)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if err := os.Mkdir(m.Policy+".lock", 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Test(ctx, id); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatal(err)
	}
	if err := os.Remove(m.Policy + ".lock"); err != nil {
		t.Fatal(err)
	}
	p.Description = "new version"
	writeManifest(t, dir, p)
	if _, err := m.Test(ctx, id); err == nil {
		t.Fatal("modified manifest remained approved")
	}
	if err := m.SetEnabled(id, true); err != nil {
		t.Fatal(err)
	}
	c, err := m.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	approved, err := c.Find(id)
	if err != nil || approved.Status != "Enabled" {
		t.Fatal(approved, err)
	}
	if err := os.WriteFile(path, []byte("changed"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.stage(approved, t.TempDir()); err == nil {
		t.Fatal("staged modified executable")
	}
	if _, err := m.Test(ctx, id); err == nil {
		t.Fatal("modified executable remained approved")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := m.SetEnabled(id, false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, payload, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Test(ctx, id); err == nil {
		t.Fatal("revocation failed")
	}
}

func TestBadPackagesCannotBeApproved(t *testing.T) {
	m := manager(t)
	fixture(t, m.Dir, "one", "wrong-example", func(p *Manifest) { p.InputSchema["required"] = []string{"x"} })
	fixture(t, m.Dir, "two", "invalid", func(p *Manifest) { p.OutputSchema["properties"] = "invalid" })
	fixture(t, m.Dir, "three", "external", func(p *Manifest) { p.InputSchema["$ref"] = "https://example.invalid/schema" })
	fixture(t, m.Dir, "four", "incompatible", func(p *Manifest) { p.CoreMin = "1.0.0" })
	fixture(t, m.Dir, "five", "duplicate", nil)
	fixture(t, m.Dir, "six", "duplicate", nil)
	for _, id := range []string{"wrong-example", "invalid", "external", "incompatible", "duplicate", "missing", "../bad"} {
		if err := m.SetEnabled(id, true); err == nil {
			t.Errorf("approved %s", id)
		}
	}
	if _, err := os.Stat(m.Policy); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	fixture(t, m.Dir, "valid", "valid", nil)
	if err := m.SetEnabled("valid", true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.Policy, []byte(`{"version":1,"approved":{},"approved":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Catalog(); err == nil {
		t.Fatal("ambiguous approval file")
	}
}

func TestStrictPluginResponse(t *testing.T) {
	m := sample()
	c, err := (Entry{Compatibility: "Compatible", Manifest: &m}).contract()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		`{"protocol":"1.0","id":"x","result":null}`,
		`{"protocol":"1.0","id":"y","result":{}}`,
		`{"protocol":"2.0","id":"x","result":{}}`,
		`{"protocol":"1.0","id":"x","result":{},"error":null}`,
		`{"protocol":"1.0","id":"x","result":{},"extra":1}`,
		`{"protocol":"1.0","id":"x","result":{"a":1,"a":2}}`,
		`{"protocol":"1.0","id":"x","result":{}}{}`,
		`{"protocol":"1.0","id":"x","error":{"code":"invalid","message":"private"}}`,
	} {
		if out, err := c.response("x", []byte(s)); err == nil || out != nil || strings.Contains(err.Error(), "private") {
			t.Fatal(s, err)
		}
	}
}
