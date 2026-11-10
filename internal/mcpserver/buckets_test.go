package mcpserver

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/buckets"
	"okx-mcp/internal/okx"
)

// bucketFake holds BTC in the Trading account and in Simple Earn Flexible,
// ETH, USDT and an unpriced coin, and trades BTC against USDT and USDC.
func bucketFake() *fakeExchange {
	f := newFake()
	f.balance = okx.AccountBalance{Details: []okx.CurrencyBalance{
		{Ccy: "BTC", Eq: "0.03"}, {Ccy: "USDT", Eq: "1000"}, {Ccy: "ETH", Eq: "1"}, {Ccy: "DOGE", Eq: "10"},
	}}
	f.funding = nil
	f.savings = []okx.SavingsBalance{{Ccy: "BTC", Amt: "0.05"}}
	f.instruments[okx.InstSpot] = []okx.Instrument{
		inst(okx.InstSpot, "BTC-USDT"), inst(okx.InstSpot, "BTC-USDC"), inst(okx.InstSpot, "USDC-USDT"),
		inst(okx.InstSpot, "ETH-USDT"), inst(okx.InstSpot, "OKB-USDT"),
	}
	f.tickers[okx.InstSpot] = []okx.Ticker{{InstID: "BTC-USDT", Last: "95000"}, {InstID: "BTC-USDC", Last: "95000"},
		{InstID: "USDC-USDT", Last: "1"}, {InstID: "ETH-USDT", Last: "2500"}, {InstID: "OKB-USDT", Last: "700"}}
	f.fills = bucketTrades
	return f
}

var bucketsSince = time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC) // Monday

func bucketTrades(q okx.FillQuery) []okx.Fill {
	at := func(d time.Duration) okx.Text { return ms(bucketsSince.Add(d)) }
	fill := func(ord, side, px, sz, fee, feeCcy string, ts okx.Text) okx.Fill {
		return okx.Fill{InstType: okx.InstSpot, InstID: q.InstID, OrdID: ord, BillID: ord + string(ts), Side: side, FillPx: okx.Text(px),
			FillSz: okx.Text(sz), Fee: okx.Text(fee), FeeCcy: feeCcy, Ts: ts}
	}
	switch q.InstID {
	case "BTC-USDT":
		return []okx.Fill{
			fill("2", "sell", "98000", "0.05", "-5", "USDT", at(9*24*time.Hour+11*time.Hour)),
			fill("2", "sell", "98000", "0.05", "-5", "USDT", at(9*24*time.Hour+10*time.Hour)),
			fill("1", "buy", "94000", "0.1", "-10", "USDT", at(34*time.Hour)),
			// Before the opening: not counted.
			fill("100", "buy", "60000", "1", "-60", "USDT", at(-24*time.Hour)),
		}
	case "BTC-USDC":
		// Same order number as on BTC-USDT, but a different order.
		return []okx.Fill{fill("2", "sell", "91000", "0.02", "-0.001", "OKB", at(10*24*time.Hour+10*time.Hour))}
	}
	return nil
}

func writeBuckets(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private", "buckets.json")
	err := buckets.Save(path, buckets.Config{Core: []string{"ETH", "XRP"}, Trading: []string{"BTC", "USDT"}, WeeklyTargetUSDT: "100",
		Openings: map[string]buckets.Opening{
			"BTC":  {Since: bucketsSince, Quantity: "0.1", PriceUSDT: "90000"},
			"USDT": {Since: bucketsSince, Quantity: "500", PriceUSDT: "1"},
		}})
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBucketsReport(t *testing.T) {
	ex := bucketFake()
	cs := connect(t, ex, Options{BucketsFile: writeBuckets(t)})

	r, errText := call[BucketReport](t, cs, "get_buckets", nil)
	if errText != "" {
		t.Fatal(errText)
	}
	// ETH 2500 core; BTC 0.08 (Trading + Earn) * 95000 = 7600 and 1000 USDT trading.
	if r.TotalEstimatedUSDT != "11100" || len(r.Buckets) != 3 {
		t.Fatalf("unexpected report %+v", r)
	}
	core, trading, unassigned := r.Buckets[0], r.Buckets[1], r.Buckets[2]
	if core.Name != "core" || core.ValueUSDT != "2500" || strings.Join(core.NotHeld, ",") != "XRP" {
		t.Errorf("core bucket: %+v", core)
	}
	if trading.ValueUSDT != "8600" || *trading.PortfolioPct != "77.48" || len(trading.Assets) != 2 || trading.Assets[0].Asset != "BTC" {
		t.Errorf("trading bucket: %+v", trading)
	}
	if unassigned.ValueUSDT != "0" || strings.Join(unassigned.UnpricedAssets, ",") != "DOGE" {
		t.Errorf("unassigned bucket: %+v", unassigned)
	}
	// Trades are read from the opening, one stablecoin pair at a time.
	if len(ex.fillQueries) != 2 || !ex.fillQueries[0].Begin.Equal(bucketsSince) || ex.fillQueries[0].InstID != "BTC-USDT" ||
		ex.fillQueries[1].InstID != "BTC-USDC" {
		t.Fatalf("fill queries %+v", ex.fillQueries)
	}

	tr := r.Trading
	// Average cost 92050 after the buy; order 2 makes +585, the USDC sale -21.7
	// (1820 less 0.001 OKB at 700); 0.08 held at 95000 is +236 unrealized.
	if tr.RealizedPnL != "563.3" || tr.UnrealizedPnL != "236" || tr.TotalPnL != "799.3" {
		t.Errorf("P&L: realized %s unrealized %s total %s", tr.RealizedPnL, tr.UnrealizedPnL, tr.TotalPnL)
	}
	if tr.ClosedOrders != 2 || tr.Wins != 1 || tr.Losses != 1 || tr.CashUSDT != "1000" || *tr.CashPct != "11.63" || tr.OpeningValueUSDT != "9500" || tr.Incomplete {
		t.Errorf("trading summary: %+v", tr)
	}
	if len(tr.Weeks) != 2 {
		t.Fatalf("weeks: %+v", tr.Weeks)
	}
	this, last := tr.Weeks[0], tr.Weeks[1]
	if this.WeekStart != "2026-10-26" || !this.InProgress || this.RealizedPnL != "563.3" || *this.TargetPct != "563.3" ||
		this.ClosedOrders != 2 || this.FeesUSDT != "10.7" {
		t.Errorf("this week: %+v", this)
	}
	if last.WeekStart != "2026-10-19" || last.InProgress || last.RealizedPnL != "0" || last.FeesUSDT != "10" {
		t.Errorf("last week: %+v", last)
	}
	btc := tr.Positions[0]
	if btc.Asset != "BTC" || btc.Quantity != "0.08" || btc.TrackedQuantity != "0.08" || btc.UntrackedQuantity != "0" ||
		*btc.AvgCostUSDT != "92050" || *btc.UnrealizedPct != "3.2" || strings.Join(btc.PairsRead, ",") != "BTC-USDT,BTC-USDC" {
		t.Errorf("BTC position: %+v", btc)
	}
	if !tr.Positions[1].Cash || tr.Positions[1].Asset != "USDT" {
		t.Errorf("USDT must be the trading cash: %+v", tr.Positions[1])
	}
	if !strings.Contains(strings.Join(r.Notes, "\n"), "OKB") {
		t.Errorf("OKB fee note missing: %v", r.Notes)
	}
}

func TestBucketsOpeningBeyondTradeHistoryIsIncomplete(t *testing.T) {
	ex := bucketFake()
	path := writeBuckets(t)
	cs := connect(t, ex, Options{BucketsFile: path, Now: func() time.Time { return bucketsSince.AddDate(0, 4, 0) }})
	r, errText := call[BucketReport](t, cs, "get_buckets", nil)
	if errText != "" {
		t.Fatal(errText)
	}
	if !r.Trading.Incomplete || !r.Trading.Positions[0].Incomplete || !strings.Contains(strings.Join(r.Notes, " "), "3 months") {
		t.Fatalf("expected an incomplete report: %+v %v", r.Trading, r.Notes)
	}
	if !ex.fillQueries[0].Begin.Equal(bucketsSince.AddDate(0, 4, 0).AddDate(0, -3, 0)) {
		t.Fatalf("fills must start at the retention limit: %+v", ex.fillQueries[0])
	}
}

func TestBucketsHideAmounts(t *testing.T) {
	cs := connect(t, bucketFake(), Options{BucketsFile: writeBuckets(t), HideAmounts: true})
	r, errText := call[map[string]any](t, cs, "get_buckets", nil)
	if errText != "" {
		t.Fatal(errText)
	}
	out, _ := json.Marshal(r)
	// target_pct stays: it is a percentage, and the target itself is hidden.
	for _, leak := range []string{"realized_pnl_usdt\":\"", "total_pnl_usdt", "weekly_target_usdt", "fees_usdt",
		"799.3", "8600", "0.08", `"500"`, "11100", `"quantity"`} {
		if strings.Contains(string(out), leak) {
			t.Fatalf("amount %s visible with hidden amounts: %s", leak, out)
		}
	}
	if !strings.Contains(string(out), `"cash_pct":"11.63"`) || !strings.Contains(string(out), `"wins":1`) {
		t.Fatalf("percentages and counts must stay: %s", out)
	}
}

func TestBucketsNotConfigured(t *testing.T) {
	ex := bucketFake()
	cs := connect(t, ex, Options{BucketsFile: filepath.Join(t.TempDir(), "none.json")})
	if _, errText := call[BucketReport](t, cs, "get_buckets", nil); !strings.Contains(errText, "okx-mcp buckets set") {
		t.Fatalf("expected a setup hint, got %q", errText)
	}
	if ex.callCount("Balance") != 0 || ex.callCount("AccountConfig") != 0 {
		t.Fatalf("account read without a configuration: %v", ex.calls)
	}
}

func TestBucketsRefusesWithdrawKey(t *testing.T) {
	ex := bucketFake()
	ex.config.Perm = "read_only,withdraw"
	cs := connect(t, ex, Options{BucketsFile: writeBuckets(t)})
	if _, errText := call[BucketReport](t, cs, "get_buckets", nil); !strings.Contains(errText, "refusing to read account data") {
		t.Fatalf("expected refusal, got %q", errText)
	}
	if ex.callCount("Balance") != 0 || len(ex.fillQueries) != 0 {
		t.Fatal("account data read with a withdraw-enabled key")
	}
}
