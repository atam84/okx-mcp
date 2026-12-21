package main

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func optionsFile(t *testing.T, raw string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOptionsPrecedence(t *testing.T) {
	root := t.TempDir()
	fileDir, envDir, cliDir := filepath.Join(root, "file"), filepath.Join(root, "env"), filepath.Join(root, "cli")
	raw, _ := json.Marshal(options{"common": {"config-dir": root, "demo": true}, "config": {"json": true, "config-dir": fileDir}})
	file := optionsFile(t, string(raw))
	t.Setenv(envFile, file)
	t.Setenv("OKX_CONFIG_DIR", "")
	t.Setenv(envDemo, "")
	check := func(want string, args ...string) {
		t.Helper()
		code, out := cliOutput(t, append([]string{"config", "paths"}, args...)...)
		var paths locations
		if code != 0 || json.Unmarshal([]byte(out), &paths) != nil || paths.Dir != want {
			t.Fatal(code, out)
		}
	}
	check(fileDir)
	t.Setenv("OKX_CONFIG_DIR", envDir)
	check(envDir)
	check(cliDir, "-config-dir", cliDir)
	t.Setenv(envFile, "missing")
	check(cliDir, "-config", file, "-config-dir", cliDir)
	if code, _ := cliOutput(t, "config", "paths"); code == 0 {
		t.Fatal("missing file ignored")
	}
	if code, _ := cliOutput(t, "help", "serve"); code != 0 {
		t.Fatal("help needs a valid file")
	}
}

func TestConfigScalars(t *testing.T) {
	t.Setenv(envDemo, "")
	t.Setenv(envFile, optionsFile(t, `{"common":{"demo":true},"scan":{"pairs":"ADA-USDT","interval":"15s","count":3}}`))
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	pairs := fs.String("pairs", "", "")
	count := fs.Int("count", 0, "")
	interval := fs.Duration("interval", 0, "")
	demo := demoFlag(fs)
	if err := parseFlags(fs, []string{"-demo=false", "-count=0"}); err != nil || *demo || *count != 0 || *interval != 15*time.Second || *pairs != "ADA-USDT" {
		t.Fatal(err, fs)
	}
}

func TestConfigRejectsInvalidValues(t *testing.T) {
	for _, raw := range []string{`{"unknown":{}}`, `{"serve":{"api-key":"secret-value"}}`, `{"common":{"demo":true,"demo":false}}`, `{"serve":{"enable-trading":"true"}}`, `{"scan":{"count":1.5}}`, `{"scan":{"interval":"5"}}`, `{"plugins":{"plugins-dir":"relative"}}`, `{"serve":null}`, `{"config":{"json":null}}`, `{}{}`} {
		code, out := cliOutput(t, "config", "paths", "-config", optionsFile(t, raw))
		if code == 0 || strings.Contains(out, "secret-value") {
			t.Fatal(raw, out)
		}
	}
}

func TestActionSettings(t *testing.T) {
	t.Setenv(envFile, optionsFile(t, `{"plugins install":{"dry-run":true},"plugins run":{"input":"data.json"}}`))
	for _, action := range []string{"install", "run", "list"} {
		fs := flag.NewFlagSet("plugins", flag.ContinueOnError)
		dry := fs.Bool("dry-run", false, "")
		input := fs.String("input", "", "")
		if err := parseActionFlags(fs, nil, "plugins "+action); err != nil || *dry != (action == "install") || (*input != "") != (action == "run") {
			t.Fatal(action, err)
		}
	}
}
