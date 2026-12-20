package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"okx-mcp/internal/pluginmanager"
)

func TestPluginsCLI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OKX_PLUGINS_DIR", dir)
	t.Setenv("OKX_CONFIG_DIR", t.TempDir())
	t.Setenv("OKX_API_KEY", "plugin-test-secret")
	code, out := cliOutput(t, "plugins", "list", "-json")
	if code != 0 || !strings.Contains(out, `"plugins":[]`) {
		t.Fatal(code, out)
	}
	// Use the documented manifest, replacing the platform and placeholder digest.
	var m pluginmanager.Manifest
	for file, heading := range map[string]string{"README.md": "### Plugin manifest", "README.fr.md": "### Manifeste d’un plugin"} {
		doc, err := os.ReadFile(filepath.Join("../..", file))
		if err != nil {
			t.Fatal(err)
		}
		_, section, ok := strings.Cut(string(doc), heading)
		if !ok {
			t.Fatal(file, "manifest section missing")
		}
		_, section, _ = strings.Cut(section, "```json\n")
		raw, _, _ := strings.Cut(section, "\n```")
		var example pluginmanager.Manifest
		if err := json.Unmarshal([]byte(raw), &example); err != nil {
			t.Fatal(file, err)
		}
		if m.ID != "" && !reflect.DeepEqual(m, example) {
			t.Fatal("manifest examples differ across languages")
		}
		m = example
	}
	path := filepath.Join(dir, m.ID)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "ran")
	payload := []byte(fmt.Sprintf("#!/bin/sh\ntouch '%s'\n", marker))
	m.SHA256 = fmt.Sprintf("%x", sha256.Sum256(payload))
	m.Platform = runtime.GOOS + "/" + runtime.GOARCH
	m.Language = "Python"
	m.Description = "test\x1b[2J"
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(path, "manifest.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(path, m.Executable), payload, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "installed")
	code, out = cliOutput(t, "plugins", "install", m.ID, "-from", dir, "-plugins-dir", target, "-dry-run", "-json")
	if code != 0 || !json.Valid([]byte(out)) || !strings.Contains(out, `"dry_run":true`) {
		t.Fatal(code, out)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("preview wrote to destination", err)
	}
	code, out = cliOutput(t, "plugins", "install", m.ID, "-from", dir, "-plugins-dir", target)
	if code != 0 || !strings.Contains(out, "Installed "+m.ID) {
		t.Fatal(code, out)
	}
	for _, sub := range []string{"list", "scan"} {
		code, out = cliOutput(t, "plugins", sub)
		flat := strings.Join(strings.Fields(out), " ")
		if code != 0 || !strings.Contains(flat, "PLUGIN VERSION LANGUAGE COMPATIBILITY STATUS") || !strings.Contains(flat, "count-samples 1.2.0 Python Compatible Disabled") {
			t.Fatal(code, out)
		}
		code, out = cliOutput(t, "plugins", sub, "-json")
		var cat pluginmanager.Catalog
		if code != 0 || json.Unmarshal([]byte(out), &cat) != nil || cat.CoreVersion != version || len(cat.Plugins) != 1 || cat.Plugins[0].Language != "Python" {
			t.Fatal(code, out)
		}
	}
	for _, sub := range []string{"help", "info"} {
		code, out = cliOutput(t, "plugins", sub, m.ID)
		if code != 0 || !strings.Contains(out, "Example input") || !strings.Contains(out, "Output schema") || strings.Contains(out, "\x1b") {
			t.Fatal(code, out)
		}
		code, out = cliOutput(t, "plugins", sub, m.ID, "-json")
		if code != 0 || !json.Valid([]byte(out)) || !strings.Contains(out, `"example":{"samples":[1,2,3]}`) || strings.ContainsAny(out, "\x1b") || strings.Contains(out, "plugin-test-secret") {
			t.Fatal(code, out)
		}
	}
	for _, args := range [][]string{{"doctor"}, {"validate", m.ID}, {"enable", m.ID}, {"list", "-json"}, {"disable", m.ID}} {
		code, out = cliOutput(t, append([]string{"plugins"}, args...)...)
		if code != 0 || args[0] == "list" && !strings.Contains(out, `"status":"Enabled"`) {
			t.Fatal(args, code, out)
		}
	}
	for _, args := range [][]string{{"install"}, {"install", "", "-from", dir, "-dry-run"}, {"enable", m.ID, "-dry-run"}, {"test", m.ID}, {"run", m.ID}, {"enable", m.ID, "-input", "-"}, {"validate"}, {"disable", m.ID}, {"run", m.ID, "-input", filepath.Join(path, "manifest.json")}} {
		if code, out = cliOutput(t, append([]string{"plugins"}, args...)...); code == 0 {
			t.Fatal(args, out)
		}
	}
	if err := os.WriteFile(filepath.Join(path, m.Executable), []byte("changed"), 0700); err != nil {
		t.Fatal(err)
	}
	if code, out = cliOutput(t, "plugins", "doctor"); code == 0 || !strings.Contains(out, "checksum mismatch") {
		t.Fatal(code, out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("plugin was executed", err)
	}
}

func TestPluginPathsAndHelp(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OKX_PLUGINS_DIR", dir)
	t.Setenv("OKX_CONFIG_DIR", t.TempDir())
	for _, override := range []string{"", filepath.Join(dir, "override")} {
		code, out := cliOutput(t, "config", "paths", "-json", "-plugins-dir", override)
		var loc locations
		want := override
		if want == "" {
			want = dir
		}
		if code != 0 || json.Unmarshal([]byte(out), &loc) != nil || loc.Plugins != want {
			t.Fatal(code, out)
		}
	}
	t.Setenv("OKX_PLUGINS_DIR", "relative")
	for _, args := range [][]string{{"plugins", "list"}, {"plugins", "scan", "-plugins-dir", "relative"}, {"config", "paths"}, {"plugins", "run"}, {"plugins", "info"}, {"plugins", "info", "unknown", "-plugins-dir", dir}, {"plugins", "list", "extra"}} {
		if code, out := cliOutput(t, args...); code == 0 {
			t.Fatal(args, out)
		}
	}
	for _, args := range [][]string{{"help", "plugins", "list"}, {"plugins", "info", "--help"}, {"plugins", "list", "-plugins-dir", dir}} {
		if code, out := cliOutput(t, args...); code != 0 || !strings.Contains(out, "LANGUAGE") {
			t.Fatal(args, out)
		}
	}
	if runtime.GOOS == "linux" {
		t.Setenv("OKX_PLUGINS_DIR", "")
		t.Setenv("XDG_DATA_HOME", dir)
		if got, err := pluginsDir(""); err != nil || got != filepath.Join(dir, "okx-mcp", "plugins") {
			t.Fatal(got, err)
		}
	}
}
