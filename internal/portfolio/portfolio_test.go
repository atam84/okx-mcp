package portfolio

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"ro-binance-mcp/internal/binance"
)

func testGraph() Graph {
	symbols := []binance.Symbol{
		{Symbol: "BTCUSDT", BaseAsset: "BTC", QuoteAsset: "USDT", Status: "TRADING"},
		{Symbol: "ETHBTC", BaseAsset: "ETH", QuoteAsset: "BTC", Status: "TRADING"},
		{Symbol: "STALEUSDT", BaseAsset: "STALE", QuoteAsset: "USDT", Status: "BREAK"},
	}
	tickers := []binance.Ticker{{Symbol: "BTCUSDT", Price: "100000"}, {Symbol: "ETHBTC", Price: "0.05"}, {Symbol: "STALEUSDT", Price: "123"}}
	return MakeGraph(symbols, tickers)
}

func TestConversionAndPartialValuation(t *testing.T) {
	balances := []binance.Balance{
		{Asset: "BTC", Free: "0.1", Locked: "0.05"},
		{Asset: "ETH", Free: "2", Locked: "0"},
		{Asset: "USDT", Free: "500", Locked: "0"},
		{Asset: "STALE", Free: "2", Locked: "0"},
		{Asset: "ZERO", Free: "0", Locked: "0"},
	}
	snap, err := Build("spot", balances, testGraph(), time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC))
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
	if snap.Positions[0].Asset != "BTC" || snap.Positions[0].Quantity != "0.15" {
		t.Errorf("locked balance not included: %+v", snap.Positions[0])
	}
	if *snap.Positions[0].AllocationPct != "58.82" {
		t.Errorf("BTC allocation %q, expected 58.82", *snap.Positions[0].AllocationPct)
	}
	if snap.Positions[1].Asset != "ETH" || *snap.Positions[1].PriceUSDT != "5000" {
		t.Errorf("indirect ETH conversion incorrect: %+v", snap.Positions[1])
	}
	if snap.Positions[3].Valued || snap.Positions[3].ValueUSDT != nil || snap.Positions[3].AllocationPct != nil {
		t.Error("unpriced asset has price")
	}
}

func TestInverseRate(t *testing.T) {
	g := MakeGraph([]binance.Symbol{{Symbol: "USDTFOO", BaseAsset: "USDT", QuoteAsset: "FOO", Status: "TRADING"}}, []binance.Ticker{{Symbol: "USDTFOO", Price: "2"}})
	rate, route, ok := g.QuoteRate("FOO")
	if !ok || format(rate, 8) != "0.5" || len(route) != 2 {
		t.Fatalf("inverse quote failed %v %v %v", rate, route, ok)
	}
}

func TestRouteLimitedToThreeMarkets(t *testing.T) {
	symbols := []binance.Symbol{
		{Symbol: "AB", BaseAsset: "A", QuoteAsset: "B", Status: "TRADING"},
		{Symbol: "BC", BaseAsset: "B", QuoteAsset: "C", Status: "TRADING"},
		{Symbol: "CD", BaseAsset: "C", QuoteAsset: "D", Status: "TRADING"},
		{Symbol: "DUSDT", BaseAsset: "D", QuoteAsset: "USDT", Status: "TRADING"},
	}
	tickers := []binance.Ticker{{Symbol: "AB", Price: "1"}, {Symbol: "BC", Price: "1"}, {Symbol: "CD", Price: "1"}, {Symbol: "DUSDT", Price: "1"}}
	g := MakeGraph(symbols, tickers)
	if _, _, ok := g.QuoteRate("B"); !ok {
		t.Error("three-market route must be priced")
	}
	if _, _, ok := g.QuoteRate("A"); ok {
		t.Error("four-market route must not be priced")
	}
}

func TestInvalidBalance(t *testing.T) {
	_, err := Build("spot", []binance.Balance{{Asset: "BTC", Free: "not a number", Locked: "0"}}, Graph{}, time.Now())
	if err == nil {
		t.Error("invalid balance must fail")
	}
}

func TestPortfolioCombinesWallets(t *testing.T) {
	wallets := []Wallet{
		{Name: "spot", Balances: []binance.Balance{{Asset: "BTC", Free: "0.1", Locked: "0"}, {Asset: "USDT", Free: "100", Locked: "0"}}},
		{Name: "funding", Balances: []binance.Balance{
			{Asset: "USDT", Free: "50", Locked: "0", Freeze: "25", Withdrawing: "25"},
			{Asset: "STALE", Free: "1", Locked: "0", Freeze: "0", Withdrawing: "0"},
		}},
	}
	p, err := BuildPortfolio(wallets, testGraph(), time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if p.TotalEstimatedUSDT != "10200" || strings.Join(p.WalletsIncluded, ",") != "spot,funding" {
		t.Fatalf("unexpected portfolio %+v", p)
	}
	if len(p.Holdings) != 3 || p.Holdings[0].Asset != "BTC" || p.Holdings[1].Asset != "USDT" || p.Holdings[2].Asset != "STALE" {
		t.Fatalf("unexpected order %+v", p.Holdings)
	}
	usdt := p.Holdings[1]
	if usdt.Quantity != "200" || len(usdt.Wallets) != 2 || usdt.Wallets[1] != (WalletQuantity{Wallet: "funding", Quantity: "100"}) {
		t.Fatalf("USDT not summed across wallets: %+v", usdt)
	}
	if !p.PartialValuation || p.UnpricedAssets[0] != "STALE" || p.NotIncluded == "" {
		t.Fatalf("partial valuation not reported: %+v", p)
	}
}

func TestHideAmountsRemovesQuantitiesAndValues(t *testing.T) {
	wallets := []Wallet{{Name: "spot", Balances: []binance.Balance{{Asset: "BTC", Free: "0.123456", Locked: "0"}, {Asset: "USDT", Free: "777", Locked: "0"}}}}
	p, err := BuildPortfolio(wallets, testGraph(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	snap, err := Build("spot", wallets[0].Balances, testGraph(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p.HideAmounts()
	snap.HideAmounts()
	for _, v := range []any{p, snap} {
		out, _ := json.Marshal(v)
		for _, leak := range []string{"0.123456", "777", "12345.6", "total_estimated_usdt"} {
			if strings.Contains(string(out), leak) {
				t.Fatalf("amount %q visible after HideAmounts: %s", leak, out)
			}
		}
		if !strings.Contains(string(out), `"allocation_pct"`) || !strings.Contains(string(out), `"amounts_hidden":true`) {
			t.Fatalf("allocation or flag missing: %s", out)
		}
	}
}

func TestSimpleEarnFlexibleIsPricedAsItsUnderlying(t *testing.T) {
	symbols := []binance.Symbol{
		{Symbol: "BTCUSDT", BaseAsset: "BTC", QuoteAsset: "USDT", Status: "TRADING"},
		{Symbol: "LDOUSDT", BaseAsset: "LDO", QuoteAsset: "USDT", Status: "TRADING"},
	}
	tickers := []binance.Ticker{{Symbol: "BTCUSDT", Price: "100000"}, {Symbol: "LDOUSDT", Price: "2"}}
	g := MakeGraph(symbols, tickers)
	spot := []binance.Balance{
		{Asset: "BTC", Free: "0.1", Locked: "0"},
		{Asset: "LDBTC", Free: "0.2", Locked: "0"}, // Simple Earn Flexible BTC
		{Asset: "LDO", Free: "10", Locked: "0"},    // Lido DAO: a listed asset, not Earn
		{Asset: "LDXYZ", Free: "5", Locked: "0"},   // no price for XYZ either
	}
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)

	snap, err := Build("spot", spot, g, now)
	if err != nil {
		t.Fatal(err)
	}
	if snap.TotalEstimatedUSDT != "30020" || len(snap.UnpricedAssets) != 1 || snap.UnpricedAssets[0] != "LDXYZ" {
		t.Fatalf("unexpected spot snapshot %+v", snap)
	}
	for _, pos := range snap.Positions {
		switch pos.Asset {
		case "LDBTC":
			if pos.EarnUnderlying != "BTC" || *pos.PriceUSDT != "100000" || strings.Join(pos.ConversionPath, ">") != "LDBTC>BTC>USDT" {
				t.Fatalf("LDBTC not priced as BTC: %+v", pos)
			}
		case "LDO":
			if pos.EarnUnderlying != "" || *pos.PriceUSDT != "2" {
				t.Fatalf("LDO must keep its own price: %+v", pos)
			}
		}
	}

	p, err := BuildPortfolio([]Wallet{{Name: "spot", Balances: spot}}, g, now)
	if err != nil {
		t.Fatal(err)
	}
	if p.TotalEstimatedUSDT != "30020" || strings.Join(p.WalletsIncluded, ",") != "spot,"+EarnWallet {
		t.Fatalf("unexpected portfolio %+v", p)
	}
	btc := p.Holdings[0]
	if btc.Asset != "BTC" || btc.Quantity != "0.3" || len(btc.Wallets) != 2 ||
		btc.Wallets[1] != (WalletQuantity{Wallet: EarnWallet, Quantity: "0.2"}) {
		t.Fatalf("Earn BTC not merged into BTC: %+v", btc)
	}
	if strings.Contains(p.NotIncluded, "Simple Earn,") || !strings.Contains(p.NotIncluded, "Simple Earn Locked") {
		t.Fatalf("not_included must say only Locked Earn is missing: %q", p.NotIncluded)
	}
}
