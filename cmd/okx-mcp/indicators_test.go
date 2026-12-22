package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"okx-mcp/internal/daemon"
	"okx-mcp/internal/indicatorhistory"
	"okx-mcp/internal/okx"
)

type swingTickers struct{ swingMarket }

func (*swingTickers) Tickers(context.Context, string) ([]okx.Ticker, error) {
	return []okx.Ticker{{InstID: "OP-USDT", Last: "101.5"}}, nil
}

func TestIndicatorsCommand(t *testing.T) {
	isolateStore(t)
	t.Setenv("OKX_API_KEY", "never-loaded")
	market := &swingTickers{}
	publicFetcher = func(bool) (daemon.Market, error) { return market, nil }
	code, out := cliOutput(t, "indicators", "show", "-instrument", "op-usdt", "-limit", "48", "-current")
	if code != 0 || !strings.Contains(out, "OP-USDT 1h") || !strings.Contains(out, "in progress") || !strings.Contains(out, "macd_cross_") {
		t.Fatal(code, out)
	}
	code, out = cliOutput(t, "indicators", "-instrument", "OP-USDT", "-limit", "48", "-offline", "-json")
	r := decode[indicatorhistory.Report](t, out)
	if code != 0 || len(r.Rows) != 48 || r.Missing != 0 || r.Current != nil {
		t.Fatal(code, out)
	}
	if code, out = cliOutput(t, "indicators", "update"); code != 0 || !strings.Contains(out, `"computed": 49`) {
		t.Fatal(code, out)
	}
	if code, out = cliOutput(t, "indicators", "update", "-instrument", "OP-USDT", "-timeframe", "1h"); code != 0 || !strings.Contains(out, `"computed": 0`) {
		t.Fatal(code, out)
	}
	if code, out = cliOutput(t, "indicators", "rebuild"); code != 0 || !strings.Contains(out, `"computed": 49`) {
		t.Fatal(code, out)
	}
	if code, out = cliOutput(t, "data", "stats"); code != 0 || !strings.Contains(out, `"rows": 49`) {
		t.Fatal(code, out)
	}
	file := filepath.Join(t.TempDir(), "op.csv")
	if code, out = cliOutput(t, "indicators", "export", "-instrument", "OP-USDT", "-out", file); code != 0 {
		t.Fatal(out)
	}
	raw, err := os.ReadFile(file)
	if err != nil || strings.Count(string(raw), "\n") != 50 || !strings.HasPrefix(string(raw), "open_time,close_time,close,rsi_14") {
		t.Fatal(string(raw), err)
	}
	for _, bad := range [][]string{{"show"}, {"export"}, {"frob"}, {"update", "-timeframe", "1m"}, {"update", "-instrument", "ADA-USDT"}, {"show", "-instrument", "OP-USDT", "-current", "-offline"},
		{"export", "-instrument", "OP-USDT", "-out", file}, {"show", "-instrument", "OP-USDT", "-limit", "0"}} {
		if code, out := cliOutput(t, append([]string{"indicators"}, bad...)...); code == 0 {
			t.Errorf("accepted %v: %s", bad, out)
		}
	}
}
