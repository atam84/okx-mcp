package mcpserver

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ro-binance-mcp/internal/binance"
	"ro-binance-mcp/internal/buckets"
)

// bucketFake holds BTC in Spot and in Simple Earn Flexible (LDBTC), ETH,
// USDT and an unpriced coin, and trades BTC against USDT and USDC.
type bucketFake struct{ *tradeFake }

func (f *bucketFake) SpotAccount(context.Context) (binance.Account, error) {
	f.count("SpotAccount")
	return binance.Account{Balances: []binance.Balance{
		{Asset: "BTC", Free: "0.03", Locked: "0"}, {Asset: "LDBTC", Free: "0.05", Locked: "0"},
		{Asset: "USDT", Free: "1000", Locked: "0"}, {Asset: "ETH", Free: "1", Locked: "0"}, {Asset: "DOGE", Free: "10", Locked: "0"},
	}}, nil
}

func (f *bucketFake) FundingAssets(context.Context) ([]binance.Balance, error) {
	f.count("FundingAssets")
	return nil, nil
}

func (f *bucketFake) Symbols(context.Context) (binance.ExchangeInfo, error) {
	f.count("Symbols")
	return binance.ExchangeInfo{Symbols: []binance.Symbol{
		{Symbol: "BTCUSDT", BaseAsset: "BTC", QuoteAsset: "USDT", Status: "TRADING"},
		{Symbol: "BTCUSDC", BaseAsset: "BTC", QuoteAsset: "USDC", Status: "TRADING"},
		{Symbol: "USDCUSDT", BaseAsset: "USDC", QuoteAsset: "USDT", Status: "TRADING"},
		{Symbol: "ETHUSDT", BaseAsset: "ETH", QuoteAsset: "USDT", Status: "TRADING"},
		{Symbol: "BNBUSDT", BaseAsset: "BNB", QuoteAsset: "USDT", Status: "TRADING"},
	}}, nil
}

func (f *bucketFake) Prices(context.Context) ([]binance.Ticker, error) {
	f.count("Prices")
	return []binance.Ticker{{Symbol: "BTCUSDT", Price: "95000"}, {Symbol: "BTCUSDC", Price: "95000"},
		{Symbol: "USDCUSDT", Price: "1"}, {Symbol: "ETHUSDT", Price: "2500"}, {Symbol: "BNBUSDT", Price: "700"}}, nil
}

var bucketsSince = time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC) // Monday

func bucketTrades(q binance.TradeQuery) []binance.SpotTrade {
	at := func(d time.Duration) binance.Text { return ms(bucketsSince.Add(d)) }
	switch q.Symbol {
	case "BTCUSDT":
		return []binance.SpotTrade{
			// Before the opening: not counted.
			{ID: "1", OrderID: "100", Price: "60000", Qty: "1", QuoteQty: "60000", Commission: "60", CommissionAsset: "USDT", Time: at(-24 * time.Hour), IsBuyer: "true"},
			{ID: "2", OrderID: "1", Price: "94000", Qty: "0.1", QuoteQty: "9400", Commission: "10", CommissionAsset: "USDT", Time: at(34 * time.Hour), IsBuyer: "true"},
			{ID: "3", OrderID: "2", Price: "98000", Qty: "0.05", QuoteQty: "4900", Commission: "5", CommissionAsset: "USDT", Time: at(9*24*time.Hour + 10*time.Hour), IsBuyer: "false"},
			{ID: "4", OrderID: "2", Price: "98000", Qty: "0.05", QuoteQty: "4900", Commission: "5", CommissionAsset: "USDT", Time: at(9*24*time.Hour + 11*time.Hour), IsBuyer: "false"},
		}
	case "BTCUSDC":
		// Same order number as on BTCUSDT, but a different order.
		return []binance.SpotTrade{{ID: "1", OrderID: "2", Price: "91000", Qty: "0.02", QuoteQty: "1820", Commission: "0.001",
			CommissionAsset: "BNB", Time: at(10*24*time.Hour + 10*time.Hour), IsBuyer: "false"}}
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
	ex := &bucketFake{&tradeFake{fakeExchange: newFake(), spot: bucketTrades}}
	path := writeBuckets(t)
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC) // Saturday
	cs := connect(t, ex, Options{BucketsFile: path, Now: func() time.Time { return now }})

	r, errText := call[BucketReport](t, cs, "get_buckets", nil)
	if errText != "" {
		t.Fatal(errText)
	}
	// ETH 2500 core; BTC 0.08 (Spot + Earn) * 95000 = 7600 and 1000 USDT trading.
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

	tr := r.Trading
	// Average cost 92050 after the buy; order 2 makes +585, the USDC sale -21.7
	// (1820 less 0.001 BNB at 700); 0.08 held at 95000 is +236 unrealized.
	if tr.RealizedPnL != "563.3" || tr.UnrealizedPnL != "236" || tr.TotalPnL != "799.3" {
		t.Errorf("P&L: realized %s unrealized %s total %s", tr.RealizedPnL, tr.UnrealizedPnL, tr.TotalPnL)
	}
	if tr.ClosedOrders != 2 || tr.Wins != 1 || tr.Losses != 1 || tr.CashUSDT != "1000" || *tr.CashPct != "11.63" || tr.OpeningValueUSDT != "9500" {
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
		*btc.AvgCostUSDT != "92050" || *btc.UnrealizedPct != "3.2" || strings.Join(btc.PairsRead, ",") != "BTCUSDT,BTCUSDC" {
		t.Errorf("BTC position: %+v", btc)
	}
	if !tr.Positions[1].Cash || tr.Positions[1].Asset != "USDT" {
		t.Errorf("USDT must be the trading cash: %+v", tr.Positions[1])
	}
	if !strings.Contains(strings.Join(r.Notes, "\n"), "BNB") {
		t.Errorf("BNB fee note missing: %v", r.Notes)
	}
}

func TestBucketsHideAmounts(t *testing.T) {
	ex := &bucketFake{&tradeFake{fakeExchange: newFake(), spot: bucketTrades}}
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	cs := connect(t, ex, Options{BucketsFile: writeBuckets(t), HideAmounts: true, Now: func() time.Time { return now }})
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
	ex := &bucketFake{&tradeFake{fakeExchange: newFake()}}
	cs := connect(t, ex, Options{BucketsFile: filepath.Join(t.TempDir(), "none.json")})
	_, errText := call[BucketReport](t, cs, "get_buckets", nil)
	if !strings.Contains(errText, "buckets set") {
		t.Fatalf("expected a setup hint, got %q", errText)
	}
	if ex.callCount("SpotAccount") != 0 || ex.callCount("APIRestrictions") != 0 {
		t.Fatalf("account read without a configuration: %v", ex.calls)
	}
}

func TestBucketsRefusesWriteEnabledKey(t *testing.T) {
	ex := &bucketFake{&tradeFake{fakeExchange: newFake(), spot: bucketTrades}}
	ex.perms = binance.KeyPermissions{Summary: "the API key has write permissions enabled (enableWithdrawals)"}
	cs := connect(t, ex, Options{BucketsFile: writeBuckets(t)})
	if _, errText := call[BucketReport](t, cs, "get_buckets", nil); !strings.Contains(errText, "refusing to read account data") {
		t.Fatalf("expected refusal, got %q", errText)
	}
	if ex.callCount("SpotAccount") != 0 || len(ex.queries) != 0 {
		t.Fatal("account data read with a write-enabled key")
	}
}
