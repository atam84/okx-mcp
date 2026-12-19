package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalDashboard(t *testing.T) {
	dir := t.TempDir()
	args := []string{"-input", "../../examples/account.json", "-out", filepath.Join(dir, "out.html"), "-equity", filepath.Join(dir, "equity.json"), "-alerts", filepath.Join(dir, "alerts.json")}
	t.Setenv(envHideAmounts, "true")
	if err := runDashboard(args[:4]); err == nil {
		t.Fatal("privacy flag")
	}
	t.Setenv(envHideAmounts, "false")
	if err := runEquity([]string{"-file", args[5], "-input", "../../examples/equity.json"}); err != nil {
		t.Fatal(err)
	}
	if err := runAlerts([]string{"-state", args[7], "-rules", "../../examples/alerts.json", "-replay", "../../examples/prices.json"}); err != nil {
		t.Fatal(err)
	}
	if err := runDashboard(args); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(args[3])
	for _, want := range []string{"<polyline", "btc-haut", "ETH-USDT-SWAP", "1250.00"} {
		if err != nil || !strings.Contains(string(data), want) {
			t.Fatal(want, err)
		}
	}
}
