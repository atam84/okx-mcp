package portfolio

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

func spotInst(base, quote, state string) okx.Instrument {
	return okx.Instrument{InstType: okx.InstSpot, InstID: base + "-" + quote, BaseCcy: base, QuoteCcy: quote, State: state}
}

func testGraph() Graph {
	instruments := []okx.Instrument{
		spotInst("BTC", "USDT", "live"),
		spotInst("ETH", "BTC", "live"),
		spotInst("STALE", "USDT", "suspend"),
	}
	tickers := []okx.Ticker{{InstID: "BTC-USDT", Last: "100000"}, {InstID: "ETH-BTC", Last: "0.05"}, {InstID: "STALE-USDT", Last: "123"}}
	return MakeGraph(instruments, tickers)
}

func TestConversionAndPartialValuation(t *testing.T) {
	balances := []Balance{
		{Asset: "BTC", Total: "0.15", Available: "0.1", Frozen: "0.05"},
		{Asset: "ETH", Total: "2"},
		{Asset: "USDT", Total: "500"},
		{Asset: "STALE", Total: "2"},
		{Asset: "ZERO", Total: "0"},
	}
	snap, err := Build("trading", balances, testGraph(), time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if snap.TotalEstimatedUSDT != "25500" {
		t.Errorf("total %q expected 25500", snap.TotalEstimatedUSDT)
	}
	if !snap.PartialValuation || len(snap.UnpricedAssets) != 1 || snap.UnpricedAssets[0] != "STALE" {
		t.Errorf("partial incorrect: %+v", snap)
	}
	if len(snap.Positions) != 4 {
		t.Errorf("expected 4 nonzero positions, got %d", len(snap.Positions))
	}
	if p := snap.Positions[0]; p.Asset != "BTC" || p.Quantity != "0.15" || p.Available != "0.1" || p.Frozen != "0.05" || *p.AllocationPct != "58.82" {
		t.Errorf("BTC position %+v", p)
	}
	if snap.Positions[1].Asset != "ETH" || *snap.Positions[1].PriceUSDT != "5000" {
		t.Errorf("indirect ETH conversion incorrect: %+v", snap.Positions[1])
	}
	if snap.Positions[3].Valued || snap.Positions[3].ValueUSDT != nil || snap.Positions[3].AllocationPct != nil {
		t.Error("unpriced asset has price")
	}
}

func TestInverseRate(t *testing.T) {
	g := MakeGraph([]okx.Instrument{spotInst("USDT", "FOO", "live")}, []okx.Ticker{{InstID: "USDT-FOO", Last: "2"}})
	rate, route, ok := g.QuoteRate("FOO")
	if !ok || format(rate, 8) != "0.5" || len(route) != 2 {
		t.Fatalf("inverse quote failed %v %v %v", rate, route, ok)
	}
}

func TestRouteLimitedToThreeMarkets(t *testing.T) {
	instruments := []okx.Instrument{spotInst("A", "B", "live"), spotInst("B", "C", "live"), spotInst("C", "D", "live"), spotInst("D", "USDT", "live")}
	tickers := []okx.Ticker{{InstID: "A-B", Last: "1"}, {InstID: "B-C", Last: "1"}, {InstID: "C-D", Last: "1"}, {InstID: "D-USDT", Last: "1"}}
	g := MakeGraph(instruments, tickers)
	if _, _, ok := g.QuoteRate("B"); !ok {
		t.Error("three-market route must be priced")
	}
	if _, _, ok := g.QuoteRate("A"); ok {
		t.Error("four-market route must not be priced")
	}
}

func TestInvalidBalance(t *testing.T) {
	if _, err := Build("trading", []Balance{{Asset: "BTC", Total: "not a number"}}, Graph{}, time.Now()); err == nil {
		t.Error("invalid balance must fail")
	}
}

func TestWalletConversions(t *testing.T) {
	trading := TradingBalances(okx.AccountBalance{Details: []okx.CurrencyBalance{
		{Ccy: "USDT", Eq: "1020", CashBal: "1000", AvailBal: "900", FrozenBal: "100", Upl: "20", SpotUpl: "", OpenAvgPx: ""},
		{Ccy: "BTC", Eq: "", CashBal: "0.5", AvailBal: "0.5", FrozenBal: "0", OpenAvgPx: "60000", SpotUpl: "1500"},
	}})
	if trading[0] != (Balance{Asset: "USDT", Total: "1020", Available: "900", Frozen: "100", UnrealizedPnL: "20"}) {
		t.Errorf("USDT %+v", trading[0])
	}
	// Equity falls back to the cash balance; zero amounts are left out.
	if trading[1] != (Balance{Asset: "BTC", Total: "0.5", Available: "0.5", SpotAvgCostUSD: "60000", SpotUnrealizedPnLUSD: "1500"}) {
		t.Errorf("BTC %+v", trading[1])
	}
	funding := FundingBalances([]okx.FundingBalance{{Ccy: "ETH", Bal: "2", AvailBal: "1.5", FrozenBal: "0.5"}})
	if funding[0] != (Balance{Asset: "ETH", Total: "2", Available: "1.5", Frozen: "0.5"}) {
		t.Errorf("funding %+v", funding[0])
	}
	savings := SavingsBalances([]okx.SavingsBalance{{Ccy: "USDT", Amt: "300", LoanAmt: "250", PendingAmt: "50"}})
	if savings[0] != (Balance{Asset: "USDT", Total: "300"}) {
		t.Errorf("savings %+v", savings[0])
	}
}

func TestPortfolioCombinesWallets(t *testing.T) {
	wallets := []Wallet{
		{Name: TradingWallet, Balances: []Balance{{Asset: "BTC", Total: "0.1"}, {Asset: "USDT", Total: "100"}}},
		{Name: FundingWallet, Balances: []Balance{{Asset: "USDT", Total: "50"}, {Asset: "STALE", Total: "1"}}},
		{Name: SavingsWallet, Balances: []Balance{{Asset: "USDT", Total: "50"}}},
	}
	p, err := BuildPortfolio(wallets, testGraph(), time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if p.TotalEstimatedUSDT != "10200" || strings.Join(p.WalletsIncluded, ",") != "trading,funding,simple_earn_flexible" {
		t.Fatalf("unexpected portfolio %+v", p)
	}
	if len(p.Holdings) != 3 || p.Holdings[0].Asset != "BTC" || p.Holdings[1].Asset != "USDT" || p.Holdings[2].Asset != "STALE" {
		t.Fatalf("unexpected order %+v", p.Holdings)
	}
	usdt := p.Holdings[1]
	if usdt.Quantity != "200" || len(usdt.Wallets) != 3 || usdt.Wallets[2] != (WalletQuantity{Wallet: SavingsWallet, Quantity: "50"}) {
		t.Fatalf("USDT not summed across wallets: %+v", usdt)
	}
	if !p.PartialValuation || p.UnpricedAssets[0] != "STALE" || p.NotIncluded == "" {
		t.Fatalf("partial valuation not reported: %+v", p)
	}
}

func TestLiabilitiesReduceTheTotal(t *testing.T) {
	wallets := []Wallet{{Name: TradingWallet, Balances: []Balance{{Asset: "BTC", Total: "0.1"}, {Asset: "USDT", Total: "-2000"}}}}
	p, err := BuildPortfolio(wallets, testGraph(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if p.TotalEstimatedUSDT != "8000" || p.Holdings[1].Asset != "USDT" || *p.Holdings[1].ValueUSDT != "-2000" {
		t.Fatalf("borrowed USDT must count as negative: %+v", p)
	}
}

func TestHideAmountsRemovesQuantitiesAndValues(t *testing.T) {
	wallets := []Wallet{{Name: TradingWallet, Balances: []Balance{
		{Asset: "BTC", Total: "0.123456", Available: "0.12", Frozen: "0.003456", SpotAvgCostUSD: "61000", SpotUnrealizedPnLUSD: "4814"},
		{Asset: "USDT", Total: "777", UnrealizedPnL: "33"},
	}}}
	p, err := BuildPortfolio(wallets, testGraph(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	snap, err := Build("trading", wallets[0].Balances, testGraph(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p.HideAmounts()
	snap.HideAmounts()
	for _, v := range []any{p, snap} {
		out, _ := json.Marshal(v)
		for _, leak := range []string{"0.123456", "777", "12345.6", "0.003456", "4814", `"33"`, "total_estimated_usdt"} {
			if strings.Contains(string(out), leak) {
				t.Fatalf("amount %q visible after HideAmounts: %s", leak, out)
			}
		}
		if !strings.Contains(string(out), `"allocation_pct"`) || !strings.Contains(string(out), `"amounts_hidden":true`) {
			t.Fatalf("allocation or flag missing: %s", out)
		}
	}
	// The average cost is a price, not an amount.
	if snap.Positions[0].SpotAvgCostUSD != "61000" {
		t.Fatalf("average cost removed: %+v", snap.Positions[0])
	}
}
