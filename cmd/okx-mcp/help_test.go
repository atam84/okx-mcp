package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"golang.org/x/mod/semver"
)

// Use a file rather than an undrained pipe so the full flag list fits.
func cliOutput(t *testing.T, args ...string) (int, string) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "cli-")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	oldOut, oldErr := os.Stdout, os.Stderr
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
	os.Stdout, os.Stderr = f, f
	code := dispatch(args)
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return code, string(data)
}

func TestHelpTopics(t *testing.T) {
	t.Setenv("OKX_API_KEY", "secret-sentinel")
	code, usage := cliOutput(t, "--help")
	if code != 0 || !strings.Contains(usage, version) {
		t.Fatal(code, usage)
	}
	seen := map[string]bool{}
	for _, c := range commands() {
		if seen[c.name] || !strings.Contains(usage, "  "+c.name+" ") {
			t.Fatal("missing or duplicate command", c.name)
		}
		seen[c.name] = true
		for _, args := range [][]string{{"help", c.name}, {c.name, "--help"}, {c.name, "-h"}} {
			code, out := cliOutput(t, args...)
			if code != 0 || !strings.Contains(out, "okx-mcp "+c.name+" ") || strings.Contains(out, "secret-sentinel") {
				t.Fatal(args, code, out)
			}
		}
	}
	for _, sub := range []string{"show", "set"} {
		code, out := cliOutput(t, "help", "buckets", sub)
		if code != 0 || !strings.Contains(out, "-file") {
			t.Fatal(code, out)
		}
	}
	for _, args := range [][]string{{"help", "unknown"}, {"help", "forget", "-demo"}, {"unknown"}, {"buckets"}, {"help", "buckets", "invalid"}} {
		if code, _ := cliOutput(t, args...); code == 0 {
			t.Fatal(args)
		}
	}
	code, out := cliOutput(t, "help", "env")
	if code != 0 || !strings.Contains(out, "OKX_API_KEY") || strings.Contains(out, "secret-sentinel") {
		t.Fatal(code, out)
	}
}
func TestVersionAndPlugin(t *testing.T) {
	for _, arg := range []string{"--version", "version", "-version"} {
		code, out := cliOutput(t, arg)
		if code != 0 || out != version+"\n" || strings.TrimSpace(version) == "" {
			t.Fatal(arg, code, out)
		}
	}
	source, err := os.ReadFile("VERSION")
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := os.ReadFile("../../packaging/claude-code-plugin/.claude-plugin/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct{ Version string }
	if version != string(bytes.TrimSpace(source)) || !semver.IsValid("v"+version) {
		t.Fatal("invalid core version", version)
	}
	// The Claude Code integration and the core have independent release cycles.
	if err := json.Unmarshal(plugin, &cfg); err != nil || !semver.IsValid("v"+cfg.Version) {
		t.Fatal("invalid Claude Code plugin version", err)
	}
}

func TestRetiredSkillsFlag(t *testing.T) {
	code, out := cliOutput(t, "serve", "-skills-dir", t.TempDir(), "--help")
	if code == 0 || !strings.Contains(out, "flag provided but not defined: -skills-dir") {
		t.Fatalf("code %d: %s", code, out)
	}
}
