package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"okx-mcp/internal/localdata"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/worth"
)

// valueFake answers the read requests of the value history.
type valueFake struct {
	perm     string
	usdt     string
	deposits []okx.Deposit
	calls    int
}

func (f *valueFake) AccountConfig(context.Context) (okx.AccountConfig, error) {
	f.calls++
	return okx.AccountConfig{UID: "42", Perm: f.perm}, nil
}

func (f *valueFake) Balance(context.Context) (okx.AccountBalance, error) {
	f.calls++
	return okx.AccountBalance{Details: []okx.CurrencyBalance{{Ccy: "OP", Eq: "100"}, {Ccy: "USDT", Eq: okx.Text(f.usdt)}}}, nil
}

func (f *valueFake) FundingBalances(context.Context) ([]okx.FundingBalance, error) {
	f.calls++
	return nil, nil
}

func (f *valueFake) SavingsBalances(context.Context) ([]okx.SavingsBalance, error) {
	f.calls++
	return nil, nil
}

func (f *valueFake) Instruments(context.Context, string) ([]okx.Instrument, error) {
	f.calls++
	return []okx.Instrument{{InstType: okx.InstSpot, InstID: "OP-USDT", BaseCcy: "OP", QuoteCcy: "USDT", State: "live"},
		{InstType: okx.InstSpot, InstID: "SOL-USDT", BaseCcy: "SOL", QuoteCcy: "USDT", State: "live"}}, nil
}

func (f *valueFake) Tickers(context.Context, string) ([]okx.Ticker, error) {
	f.calls++
	return []okx.Ticker{{InstID: "OP-USDT", Last: "3"}, {InstID: "SOL-USDT", Last: "100"}}, nil
}

func (f *valueFake) DepositHistory(_ context.Context, before int64) ([]okx.Deposit, error) {
	f.calls++
	if before != 0 {
		return nil, nil
	}
	return f.deposits, nil
}

func (f *valueFake) WithdrawalHistory(context.Context, int64) ([]okx.Withdrawal, error) {
	f.calls++
	return nil, nil
}

func (f *valueFake) HistoryCandles(_ context.Context, _, _ string, after int64, _ int) ([]okx.Candle, error) {
	f.calls++
	return []okx.Candle{{OpenMS: after - 1 - (after-1)%60000, Close: "95", Confirmed: true}}, nil
}

func TestValueCommand(t *testing.T) {
	isolateStore(t)
	t.Setenv(localdata.ConfigEnv, t.TempDir())
	fake := &valueFake{perm: "read_only", usdt: "200"}
	old := valueClient
	valueClient = func(string, bool) (valueReader, error) { return fake, nil }
	t.Cleanup(func() { valueClient = old })
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	at := func(days int) string { return dataTestNow.AddDate(0, 0, days).UTC().Format("2006-01-02T15:04:05Z") }
	state := write("state.json", `{"goal":"ignored","baseline":{"time":"`+at(-10)+`","holdings":{"OP":100,"USDT":50},"prices":{"OP":2}},
 "deposits":[{"time":"`+at(-5)+`","amount":150,"asset":"USDT","qty":null,"note":"card"}],
 "snapshots":[{"time":"`+at(-1)+`","holdings":{"OP":100,"USDT":200},"prices":{"OP":2.5},"value":450}]}`)
	code, out := cliOutput(t, "value", "import", "-file", state)
	if code != 0 || !strings.Contains(out, `"baseline_replaced": true`) || !strings.Contains(out, `"declared_flows_added": 1`) {
		t.Fatal(code, out)
	}
	// Offline: money in 100 x 2 + 50 + 150 = 400, value 450, hold 100 x 2.5 + 50 + 150 = 450.
	code, out = cliOutput(t, "value", "report", "-offline")
	var r worth.Report
	if err := json.Unmarshal([]byte(out), &r); code != 0 || err != nil || r.Latest == nil || r.Latest.MoneyIn != "400" || r.Latest.Market != "50" || r.Latest.Trading != "0" {
		t.Fatal(code, out, err)
	}
	// A live report takes a snapshot (OP at 3) and detects a SOL deposit, valued at its arrival price.
	fake.deposits = []okx.Deposit{{Ccy: "SOL", Amt: "1", Ts: okx.Text(strconv.FormatInt(dataTestNow.AddDate(0, 0, -2).UnixMilli(), 10)), State: "2", DepID: "9"}}
	code, out = cliOutput(t, "value")
	if code != 0 || !strings.Contains(out, `"snapshot_recorded": true`) || !strings.Contains(out, `"flows_added": 1`) || !strings.Contains(out, `"value_usdt": "500"`) {
		t.Fatal(code, out)
	}
	code, out = cliOutput(t, "value", "flows")
	if code != 0 || !strings.Contains(out, `"detection_accepted": false`) || !strings.Contains(out, `"value_usdt": "95"`) || !strings.Contains(out, `"counted": false`) {
		t.Fatal(code, out)
	}
	if code, out = cliOutput(t, "value", "flows", "-accept", "-from", at(-3)[:10]); code != 0 || !strings.Contains(out, `"detection_accepted": true`) || !strings.Contains(out, `"counted": true`) {
		t.Fatal(code, out)
	}
	if code, out = cliOutput(t, "value", "report", "-offline", "-by", "month"); code != 0 || !strings.Contains(out, `"money_in_usdt": "495"`) {
		t.Fatal(code, out)
	}
	if code, out = cliOutput(t, "data", "stats"); code != 0 || !strings.Contains(out, `"cash_flows": 2`) {
		t.Fatal(code, out)
	}
	fake.perm = "read_only,withdraw"
	if code, out := cliOutput(t, "value", "record"); code != 1 || !strings.Contains(out, "refusing to read account data") {
		t.Fatal(code, out)
	}
	for _, bad := range [][]string{{"value", "drop"}, {"value", "report", "-accept"}, {"value", "flows", "-from", "2026-01-01"}, {"value", "flows", "-offline"},
		{"value", "import"}, {"value", "report", "-by", "week"}, {"value", "report", "-limit", "500"}, {"value", "report", "extra"},
		{"value", "flows", "-accept", "-from", "2999-01-01"}} {
		if code, out := cliOutput(t, bad...); code == 0 {
			t.Errorf("accepted %v: %s", bad, out)
		}
	}
}

// Only the command line can accept detected flows.
func TestValueAcceptNotConfigurable(t *testing.T) {
	isolateStore(t)
	t.Setenv(envFile, optionsFile(t, `{"value":{"accept":true}}`))
	t.Setenv("OKX_CONFIG_DIR", t.TempDir())
	if code, out := cliOutput(t, "value", "flows"); code == 0 || !strings.Contains(out, "unknown option") {
		t.Fatal(code, out)
	}
}
