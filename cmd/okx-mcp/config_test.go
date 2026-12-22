package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"okx-mcp/internal/buckets"
	"okx-mcp/internal/localdata"
)

func TestConfigPathsWithoutCredentials(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "settings")
	t.Setenv("OKX_CONFIG_DIR", dir)
	t.Setenv("OKX_BUCKETS_FILE", "")
	t.Setenv("OKX_BOOKS_DIR", filepath.Join(root, "books"))
	t.Setenv("OKX_CANDLES_DIR", filepath.Join(root, "candles"))
	t.Setenv("OKX_DATA_DIR", filepath.Join(root, "data"))
	t.Setenv("CODEX_HOME", filepath.Join(root, "codex"))
	t.Setenv("OKX_API_KEY", "never-print-this")
	t.Setenv("OKX_DEMO", "false")
	for _, args := range [][]string{{"config", "paths", "-json"}, {"--config-paths", "-json"}, {"config", "-json"}} {
		code, out := cliOutput(t, args...)
		var loc locations
		if code != 0 || strings.Contains(out, "never-print-this") || json.Unmarshal([]byte(out), &loc) != nil {
			t.Fatal(args, code, out)
		}
		if loc.Dir != dir || loc.Buckets != filepath.Join(dir, "buckets.json") || loc.Risk != filepath.Join(dir, "risk") ||
			loc.Books != filepath.Join(root, "books", "live") || loc.Candles != filepath.Join(root, "candles", "live") ||
			loc.Codex != filepath.Join(root, "codex", "config.toml") || loc.Keychain != "okx-mcp/live" || loc.Executable == "" ||
			loc.DataStore != filepath.Join(root, "data", "live.db") {
			t.Fatal(loc)
		}
	}
	code, out := cliOutput(t, "config", "paths", "-demo")
	if code != 0 || strings.Contains(out, "never-print-this") || !strings.Contains(out, "okx-mcp/demo") || !strings.Contains(out, filepath.Join(root, "data", "demo.db")) {
		t.Fatal(code, out)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestConfigPrecedence(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "default")
	explicit := filepath.Join(root, "explicit")
	t.Setenv(localdata.ConfigEnv, base)
	t.Setenv(buckets.EnvFile, "")
	for _, tc := range []struct{ arg, want string }{{"", base}, {explicit, explicit}} {
		paths, err := serverPaths(tc.arg)
		if err != nil || paths.Dir != tc.want || paths.Risk != filepath.Join(tc.want, "risk") || paths.Buckets != filepath.Join(tc.want, "buckets.json") {
			t.Fatal(paths, err)
		}
		args := []string{"buckets", "set", "-core", "BTC", "-config-dir", tc.arg}
		if code, out := cliOutput(t, args...); code != 0 {
			t.Fatal(code, out)
		}
		if code, out := cliOutput(t, "buckets", "show", "-config-dir", tc.arg); code != 0 || !strings.Contains(out, paths.Buckets) {
			t.Fatal(code, out)
		}
	}
	file := filepath.Join(root, "override.json")
	t.Setenv(buckets.EnvFile, file)
	loc, err := configPaths(explicit, false, "")
	if err != nil || loc.Buckets != file || loc.Risk != filepath.Join(explicit, "risk") {
		t.Fatal(loc, err)
	}
	custom := filepath.Join(root, "cli.json")
	if got, err := bucketsPath(custom, explicit); err != nil || got != custom {
		t.Fatal(got, err)
	}
}

func TestRejectRelativeConfigDir(t *testing.T) {
	t.Setenv(buckets.EnvFile, "")
	for _, args := range [][]string{{"serve", "-config-dir", "relative"}, {"config", "paths", "-config-dir", "relative"}, {"buckets", "show", "-config-dir", "relative"}} {
		if code, out := cliOutput(t, args...); code == 0 || !strings.Contains(out, "absolute") {
			t.Fatal(args, code, out)
		}
	}
}

// serve checks the budgets file before starting, so a mistake shows at once.
func TestServeChecksBudgets(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "budgets.json")
	if err := os.WriteFile(bad, []byte(`{"T-ARB": {}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for want, args := range map[string][]string{
		"-budgets must be an absolute path": {"serve", "-config-dir", dir, "-budgets", "budgets.json"},
		"budgets file":                      {"serve", "-config-dir", dir, "-budgets", filepath.Join(dir, "missing.json")},
		"tag prefix before its first '-'":   {"serve", "-config-dir", dir, "-budgets", bad},
	} {
		if code, out := cliOutput(t, args...); code == 0 || !strings.Contains(out, want) {
			t.Error(args, code, out)
		}
	}
}
