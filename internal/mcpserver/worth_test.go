package mcpserver

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

func TestEquityReport(t *testing.T) {
	isolateData(t)
	ex := newFake()
	now := testNow
	cs := connect(t, ex, Options{Now: func() time.Time { return now }})
	if _, errText := call[EquityReportResult](t, cs, "get_equity_report", map[string]any{"offline": true}); !strings.Contains(errText, "no baseline and no snapshot") {
		t.Fatalf("empty history: %s", errText)
	}
	// The first snapshot is the baseline: BTC 0.15 x 100000 + 600 USDT + 2 ETH x 5000.
	r, errText := call[EquityReportResult](t, cs, "get_equity_report", nil)
	if errText != "" || !r.Recorded || r.Detection == nil || r.Detection.Requests != 2 || r.Baseline.Source != "first_snapshot" ||
		r.Baseline.Value != "25600" || len(r.Rows) != 1 || r.Latest.Result != "0" || r.Latest.Trading != "0" {
		t.Fatalf("%+v %s", r, errText)
	}
	// A day later BTC is at 110000 and 1000 USDT arrived: detected, not counted until accepted.
	now = now.Add(24 * time.Hour)
	ex.tickers[okx.InstSpot][0].Last = "110000"
	ex.balance.Details[1].Eq = "1500"
	ex.deposits = []okx.Deposit{{Ccy: "USDT", Amt: "1000", Ts: okx.Text(strconv.FormatInt(now.Add(-time.Hour).UnixMilli(), 10)), State: "2", DepID: "77"}}
	r, _ = call[EquityReportResult](t, cs, "get_equity_report", nil)
	l := r.Latest
	if !r.Recorded || r.Detection.Added != 1 || len(r.Rows) != 2 || l.Value != "29100" || l.MoneyIn != "25600" || l.Hold != "28100" ||
		l.Market != "2500" || l.Trading != "1000" || r.Flows.Accepted || len(r.Flows.DetectedOnly) != 1 || r.Flows.DetectedOnly[0].Counted ||
		!strings.Contains(strings.Join(r.Notes, " "), "-accept") {
		t.Fatalf("%+v", r)
	}
	// Within five minutes no new snapshot is taken (the month rows close on 31 October and 1 November); offline reads nothing.
	now = now.Add(time.Minute)
	if r, _ = call[EquityReportResult](t, cs, "get_equity_report", map[string]any{"by": "month"}); r.Recorded || len(r.Rows) != 2 || r.Rows[0].Period != "2026-10" || r.Rows[1].Period != "2026-11" || r.Detection == nil {
		t.Fatalf("%+v", r)
	}
	before := ex.callCount("DepositHistory")
	if r, _ = call[EquityReportResult](t, cs, "get_equity_report", map[string]any{"offline": true}); r.Detection != nil || ex.callCount("DepositHistory") != before || r.Latest.Value != "29100" {
		t.Fatalf("%+v", r)
	}
	if _, errText := call[EquityReportResult](t, cs, "get_equity_report", map[string]any{"by": "week"}); !strings.Contains(errText, "day or month") {
		t.Fatal(errText)
	}
	hidden := connect(t, ex, Options{HideAmounts: true, Now: func() time.Time { return now }})
	if r, _ = call[EquityReportResult](t, hidden, "get_equity_report", map[string]any{"offline": true}); !r.Hidden || r.Latest.Value != "" || r.Latest.TradingPct == "" {
		t.Fatalf("hidden: %+v", r)
	}
	if ex.writes() != 0 {
		t.Fatal("the equity report must not write to OKX")
	}
}
