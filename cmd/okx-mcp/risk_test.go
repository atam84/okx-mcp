package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/keyuse"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/riskstate"
)

type fakeRiskAccount struct {
	cfg okx.AccountConfig
	bal okx.AccountBalance
}

func (f *fakeRiskAccount) AccountConfig(context.Context) (okx.AccountConfig, error) {
	return f.cfg, nil
}
func (f *fakeRiskAccount) Balance(context.Context) (okx.AccountBalance, error) { return f.bal, nil }

func TestRiskShowAndRebase(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	a := &fakeRiskAccount{cfg: okx.AccountConfig{UID: "987654321", Perm: "read_only"},
		bal: okx.AccountBalance{TotalEq: "900", UTime: okx.Text(strconv.FormatInt(now.UnixMilli(), 10))}}
	root := filepath.Join(t.TempDir(), "risk")
	run := func(action string, confirm bool) (map[string]any, error) {
		t.Helper()
		var out bytes.Buffer
		err := riskCommand(context.Background(), &out, a, root, action, false, confirm, 500, now)
		var v map[string]any
		if out.Len() > 0 {
			if jerr := json.Unmarshal(out.Bytes(), &v); jerr != nil {
				t.Fatal(out.String())
			}
		}
		return v, err
	}
	if v, err := run("show", false); err != nil || v["peak_usd"] != nil || !strings.Contains(v["note"].(string), "no peak yet") {
		t.Fatal(v, err)
	}
	dir := riskstate.Dir(root, false, "987654321")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := riskstate.WritePeak(dir, "1000"); err != nil {
		t.Fatal(err)
	}
	v, err := run("show", false)
	if err != nil || v["peak_usd"] != "1000" || v["floor_usd"] != "950.00" || v["drawdown_bps"] != "1000.0" || v["entries_suspended"] != true {
		t.Fatal(v, err)
	}
	if v, err = run("rebase", false); err == nil || v["applied"] != false || v["new_peak_usd"] != "900" {
		t.Fatal(v, err)
	}
	if _, peak, _ := riskstate.ReadPeak(dir); peak != "1000" {
		t.Fatal("unconfirmed rebase changed the peak", peak)
	}
	if v, err = run("rebase", true); err != nil || v["applied"] != true || v["previous_peak_usd"] != "1000" {
		t.Fatal(v, err)
	}
	if v, err = run("show", false); err != nil || v["peak_usd"] != "900" || v["entries_suspended"] != false {
		t.Fatal(v, err)
	}
	journal, err := os.ReadFile(filepath.Join(root, "rebase.jsonl"))
	if err != nil || strings.Contains(string(journal), "987654321") || !strings.Contains(string(journal), `"previous_peak_usd":"1000","new_peak_usd":"900"`) {
		t.Fatal(string(journal), err)
	}
	if info, err := os.Stat(filepath.Join(root, "rebase.jsonl")); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	entries, err := riskstate.List(root)
	if err != nil || len(entries) != 1 || entries[0].Peak != "900" || entries[0].Account != filepath.Base(dir) {
		t.Fatal(entries, err)
	}

	// A held lock, a stale balance or a key with withdrawal rights refuses the rebase.
	unlock, err := riskstate.Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = run("rebase", true); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatal(err)
	}
	unlock()
	a.bal.UTime = okx.Text(strconv.FormatInt(now.Add(-2*time.Minute).UnixMilli(), 10))
	if _, err = run("rebase", true); err == nil {
		t.Fatal("stale equity accepted")
	}
	a.bal.UTime = okx.Text(strconv.FormatInt(now.UnixMilli(), 10))
	a.cfg.Perm = "read_only,withdraw"
	if _, err = run("show", false); err == nil {
		t.Fatal("withdrawal key accepted")
	}
}

// Only the command line can confirm a rebase.
func TestRiskConfirmNotConfigurable(t *testing.T) {
	t.Setenv(envFile, optionsFile(t, `{"risk":{"confirm":true}}`))
	t.Setenv("OKX_CONFIG_DIR", t.TempDir())
	if code, out := cliOutput(t, "risk", "show", "-offline"); code == 0 || !strings.Contains(out, "unknown option") {
		t.Fatal(code, out)
	}
	t.Setenv(envFile, "")
	if code, out := cliOutput(t, "risk", "show", "-confirm"); code == 0 || !strings.Contains(out, "-confirm applies to rebase") {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "risk", "show", "-offline"); code != 0 || strings.TrimSpace(out) != "[]" {
		t.Fatal(code, out)
	}
}

// status -offline needs no network: a scheduled check exits nonzero when the
// recorded use is close to the 14-day limit (QW-3).
func TestStatusOfflineKeyExpiry(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OKX_CONFIG_DIR", dir)
	t.Setenv(envFile, "")
	t.Setenv("OKX_API_KEY", "offline-key-sentinel")
	t.Setenv("OKX_API_SECRET", "secret")
	t.Setenv("OKX_API_PASSPHRASE", "pass")
	code, out := cliOutput(t, "status", "-offline")
	if code != 0 || !strings.Contains(out, "none recorded") || strings.Contains(out, "offline-key-sentinel") {
		t.Fatal(code, out)
	}
	keyuse.Open(dir, false, "offline-key-sentinel").Touch(time.Now().Add(-12*24*time.Hour), false)
	if code, out = cliOutput(t, "status", "-offline"); code == 0 || !strings.Contains(out, keyuse.SoonEvent) {
		t.Fatal(code, out)
	}
	if code, out = cliOutput(t, "status", "-offline", "-demo"); code != 0 || !strings.Contains(out, "none recorded") {
		t.Fatal("demo record mixed with live", code, out)
	}
}
