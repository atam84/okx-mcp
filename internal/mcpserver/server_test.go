package mcpserver

import (
	"context"
	"errors"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/keyuse"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

var readTools = []string{"analyze_order_book", "analyze_spot_regime", "backtest_ladder", "backtest_news_event", "backtest_spot", "calculate_spot_profitability", "check_key_permissions", "compare_news_scenarios", "get_asset_news", "get_asset_price", "get_buckets", "get_candles", "get_equity_report", "get_event_statistics", "get_fee_rates", "get_funding_balances", "get_funding_rate", "get_indicator_history", "get_instrument", "get_latest_news", "get_leverage", "get_news_alerts", "get_news_history", "get_news_impact", "get_news_prices", "get_open_interest", "get_open_orders", "get_order", "get_order_book", "get_order_journal", "get_plugin_help", "get_plugin_info", "get_plugin_schema", "get_portfolio", "get_portfolio_news", "get_positions", "get_spot_indicators", "get_spot_levels", "get_spot_movers", "get_strategy_pnl", "get_token_unlocks", "get_trade_history", "get_trading_balances", "get_watch_events", "list_plugins", "list_skills", "reconcile_orders", "refresh_plugins", "run_plugin", "run_skill", "scan_spot_liquidity", "search_news", "simulate_spot_orders", "simulate_spot_portfolio", "watch_list"}

var leverageTools = []string{"set_leverage"}

var watchWriteTools = []string{"ack_watch_event", "watch_add", "watch_pause", "watch_remove"}

var tradingTools = []string{"amend_order", "cancel_algo_order", "cancel_order", "close_position", "place_batch_orders", "place_order", "place_tp_sl", "place_trailing_stop", "place_trigger_order"}

func TestToolsDependOnTradingMode(t *testing.T) {
	for _, opts := range []Options{{}, {Trading: true}, {MaxLeverage: 3}, {Trading: true, MaxLeverage: 3}, {WatchWrite: true}} {
		trading := opts.Trading
		cs := connect(t, newFake(), opts)
		res, err := cs.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, tool := range res.Tools {
			names = append(names, tool.Name)
			if tool.OutputSchema == nil {
				t.Errorf("%s has no output schema", tool.Name)
			}
			writes := slices.Contains([]string{"get_news_impact", "backtest_news_event", "get_event_statistics", "compare_news_scenarios"}, tool.Name) || tool.Name == "run_skill" || tool.Name == "run_plugin" || slices.Contains(tradingTools, tool.Name) || slices.Contains(leverageTools, tool.Name)
			a := tool.Annotations
			if slices.Contains(watchWriteTools, tool.Name) {
				// Local writes: never read-only, never open-world.
				if a == nil || a.ReadOnlyHint || a.DestructiveHint == nil || a.OpenWorldHint == nil || *a.OpenWorldHint {
					t.Errorf("%s annotations %+v", tool.Name, a)
				}
				continue
			}
			if a == nil || a.ReadOnlyHint == writes || (writes && (a.DestructiveHint == nil || !*a.DestructiveHint)) {
				t.Errorf("%s annotations %+v", tool.Name, a)
			}
		}
		slices.Sort(names)
		want := slices.Clone(readTools)
		if opts.WatchWrite {
			want = append(want, watchWriteTools...)
			slices.Sort(want)
		}
		if trading {
			want = append(want, tradingTools...)
			if opts.MaxLeverage > 0 {
				want = append(want, leverageTools...)
			}
			slices.Sort(want)
		}
		if !slices.Equal(names, want) {
			t.Fatalf("trading=%v: tools %v, want %v", trading, names, want)
		}
	}
}

func TestInstructionsDescribeTheMode(t *testing.T) {
	readOnly := (&service{opts: Options{}}).instructions()
	if !strings.Contains(readOnly, "cannot place, change or cancel orders") {
		t.Errorf("read-only instructions: %s", readOnly)
	}
	if strings.Contains((&service{opts: Options{Trading: true}}).instructions(), "budgets by strategy") {
		t.Error("budgets mentioned without a budgets file")
	}
	trading := (&service{opts: Options{Trading: true, Demo: true, BudgetsFile: "/b.json"}}).instructions()
	for _, want := range []string{"Trading is enabled", "confirmation", "1000 USDT", "demo trading", "do not split", "budgets by strategy", "Never change a tag"} {
		if !strings.Contains(trading, want) {
			t.Errorf("trading instructions miss %q: %s", want, trading)
		}
	}
}

func TestPortfolioCombinesAccountsAndCaches(t *testing.T) {
	ex := newFake()
	now := testNow
	cs := connect(t, ex, Options{Now: func() time.Time { return now }})

	p, errText := call[portfolio.Portfolio](t, cs, "get_portfolio", nil)
	if errText != "" {
		t.Fatal(errText)
	}
	// 0.15 BTC * 100000 + (500 + 100) USDT + 2 ETH * 5000
	if p.TotalEstimatedUSDT != "25600" || len(p.Holdings) != 3 || p.Holdings[0].Asset != "BTC" || p.Holdings[1].Asset != "ETH" ||
		strings.Join(p.WalletsIncluded, ",") != "trading,funding,simple_earn_flexible" || len(p.Warnings) != 0 {
		t.Fatalf("unexpected portfolio %+v", p)
	}
	if usdt := p.Holdings[2]; usdt.Quantity != "600" || len(usdt.Wallets) != 2 || usdt.Wallets[1].Wallet != "simple_earn_flexible" {
		t.Fatalf("USDT %+v", usdt)
	}

	snap, errText := call[portfolio.Snapshot](t, cs, "get_trading_balances", nil)
	if errText != "" {
		t.Fatal(errText)
	}
	if btc := snap.Positions[0]; btc.Asset != "BTC" || btc.Available != "0.1" || btc.Frozen != "0.05" || btc.SpotAvgCostUSD != "80000" ||
		btc.SpotUnrealizedPnLUSD != "3000" {
		t.Fatalf("trading BTC %+v", btc)
	}
	if ex.callCount("AccountConfig") != 1 || ex.callCount("Instruments SPOT") != 1 || ex.callCount("Tickers SPOT") != 1 {
		t.Fatalf("permission check or market data not cached: %v", ex.calls)
	}
	now = now.Add(pricesTTL)
	if _, errText := call[portfolio.Snapshot](t, cs, "get_funding_balances", nil); errText != "" {
		t.Fatal(errText)
	}
	if ex.callCount("Tickers SPOT") != 2 || ex.callCount("Instruments SPOT") != 1 {
		t.Fatalf("prices not refreshed after TTL: %v", ex.calls)
	}
}

func TestSavingsFailureIsAWarning(t *testing.T) {
	ex := newFake()
	ex.savingsErr = errors.New("/api/v5/finance/savings/balance: HTTP 200, OKX error code 51000 (Parameter error)")
	cs := connect(t, ex, Options{})
	p, errText := call[portfolio.Portfolio](t, cs, "get_portfolio", nil)
	if errText != "" {
		t.Fatal(errText)
	}
	if p.TotalEstimatedUSDT != "25500" || len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "Simple Earn") ||
		slices.Contains(p.WalletsIncluded, "simple_earn_flexible") {
		t.Fatalf("expected the portfolio without Earn and a warning: %+v", p)
	}
}

var accountTools = []string{"get_portfolio", "get_trading_balances", "get_funding_balances", "get_open_orders", "get_positions", "get_trade_history"}

var accountReads = []string{"Balance", "FundingBalances", "SavingsBalances", "Positions", "PendingOrders", "PendingAlgoOrders", "Fills"}

func TestKeyPermissionGate(t *testing.T) {
	cases := []struct {
		name    string
		perm    string
		trading bool
		refusal string
	}{
		{"withdraw key", "read_only,withdraw", false, "Withdraw"},
		{"withdraw key with trading", "read_only,trade,withdraw", true, "Withdraw"},
		{"trade key on a read-only server", "read_only,trade", false, "trading is turned off"},
		{"unknown permission", "read_only,sub_account", true, "does not recognise"},
		{"no read permission", "trade", true, "Read permission"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ex := newFake()
			ex.config.Perm = tc.perm
			cs := connect(t, ex, Options{Trading: tc.trading})
			for _, tool := range accountTools {
				_, errText := call[map[string]any](t, cs, tool, nil)
				if !strings.Contains(errText, "refusing to read account data") || !strings.Contains(errText, tc.refusal) {
					t.Fatalf("%s: expected refusal, got %q", tool, errText)
				}
			}
			for _, method := range accountReads {
				if ex.callCount(method) != 0 {
					t.Fatalf("account data read with a refused key: %v", ex.calls)
				}
			}
			// Each refused call checks again, so a key fixed on OKX works at once.
			if ex.callCount("AccountConfig") != len(accountTools) {
				t.Fatalf("refusal was cached: %v", ex.calls)
			}
			ex.mu.Lock()
			ex.config.Perm = "read_only"
			ex.mu.Unlock()
			if _, errText := call[portfolio.Portfolio](t, cs, "get_portfolio", nil); errText != "" {
				t.Fatalf("fixed key still refused: %s", errText)
			}
		})
	}
}

func TestTradeKeyIsAcceptedWhenTradingIsEnabled(t *testing.T) {
	ex := newFake().tradeKey()
	cs := connect(t, ex, Options{Trading: true})
	if _, errText := call[portfolio.Portfolio](t, cs, "get_portfolio", nil); errText != "" {
		t.Fatal(errText)
	}
	perms, errText := call[okx.KeyPermissions](t, cs, "check_key_permissions", nil)
	if errText != "" || !perms.Accepted || !perms.Trade || !perms.TradingEnabled || perms.AccountMode != "futures" || perms.PositionMode != "net" {
		t.Fatalf("permissions %+v %s", perms, errText)
	}
}

func TestMissingCredentialsStillAllowsPublicData(t *testing.T) {
	ex := newFake()
	cs := connect(t, ex, Options{CredentialsErr: errors.New("no OKX API key configured: run `okx-mcp setup`")})
	if _, errText := call[map[string]any](t, cs, "get_portfolio", nil); !strings.Contains(errText, "okx-mcp setup") {
		t.Fatalf("expected setup hint, got %q", errText)
	}
	if _, errText := call[okx.KeyPermissions](t, cs, "check_key_permissions", nil); !strings.Contains(errText, "setup") {
		t.Fatalf("expected setup hint, got %q", errText)
	}
	quote, errText := call[PriceQuote](t, cs, "get_asset_price", map[string]any{"asset": " eth "})
	if errText != "" || quote.Asset != "ETH" || quote.PriceUSDT != "5000" || strings.Join(quote.ConversionPath, ">") != "ETH>BTC>USDT" {
		t.Fatalf("price lookup failed: %+v %s", quote, errText)
	}
	info, errText := call[InstrumentInfo](t, cs, "get_instrument", map[string]any{"instrument": "btc-usdt-swap"})
	if errText != "" || info.ContractValue != "0.01" || info.ContractValueAsset != "BTC" || info.SizeUnit != "contracts" ||
		info.LotSize != "0.01" || *info.LastPrice != "100000" || *info.MinOrderValueUSDT != "10" {
		t.Fatalf("instrument %+v %s", info, errText)
	}
	spot, errText := call[InstrumentInfo](t, cs, "get_instrument", map[string]any{"instrument": "BTC-USDT"})
	if errText != "" || spot.SizeUnit != "base" || spot.BaseAsset != "BTC" || *spot.Change24hPct != "4.17" || *spot.MinOrderValueUSDT != "1" {
		t.Fatalf("spot instrument %+v %s", spot, errText)
	}
	if ex.callCount("AccountConfig") != 0 {
		t.Fatal("key permissions queried without credentials")
	}
}

func TestInputValidation(t *testing.T) {
	cs := connect(t, newFake(), Options{})
	for _, asset := range []string{"", "BTC/USDT", "BTC&x=1", strings.Repeat("A", 21)} {
		if _, errText := call[PriceQuote](t, cs, "get_asset_price", map[string]any{"asset": asset}); errText == "" {
			t.Errorf("asset %q accepted", asset)
		}
	}
	if _, errText := call[PriceQuote](t, cs, "get_asset_price", map[string]any{"asset": "NOPE"}); !strings.Contains(errText, "no USDT price") {
		t.Errorf("unknown asset: %q", errText)
	}
	for _, id := range []string{"BTCUSDT", "BTC-USDT&x=1", "../BTC", "BTC-"} {
		if _, errText := call[InstrumentInfo](t, cs, "get_instrument", map[string]any{"instrument": id}); errText == "" {
			t.Errorf("instrument %q accepted", id)
		}
	}
	if _, errText := call[InstrumentInfo](t, cs, "get_instrument", map[string]any{"instrument": "DOGE-USDT"}); !strings.Contains(errText, "no spot instrument") {
		t.Errorf("unknown instrument: %q", errText)
	}
	if _, errText := call[OrderStatus](t, cs, "get_order", map[string]any{"instrument": "BTC-USDT"}); !strings.Contains(errText, "order_id or client_order_id") {
		t.Errorf("order without ID: %q", errText)
	}
}

func TestHideAmountsOnBalances(t *testing.T) {
	cs := connect(t, newFake(), Options{HideAmounts: true})
	for _, tool := range []string{"get_portfolio", "get_trading_balances"} {
		out := raw(t, cs, tool, nil)
		for _, leak := range []string{"0.15", `"500"`, "25600", "15000", `"450"`, `"3000"`} {
			if strings.Contains(out, leak) {
				t.Fatalf("%s: amount %s visible with HideAmounts: %s", tool, leak, out)
			}
		}
		if !strings.Contains(out, "allocation_pct") {
			t.Fatalf("%s: allocation missing: %s", tool, out)
		}
	}
}

// The instructions sent at initialization repeat the configured per-order
// cap, not the default (S04).
func TestInstructionsRepeatConfiguredCap(t *testing.T) {
	for _, tc := range []struct{ limit, want string }{{"110", "110 USDT"}, {"250.5", "250.5 USDT"}} {
		limit, _ := new(big.Rat).SetString(tc.limit)
		cs := connect(t, newFake().tradeKey(), Options{Trading: true, MaxOrderUSDT: limit})
		got := cs.InitializeResult().Instructions
		if !strings.Contains(got, "limited to "+tc.want+" of estimated value") || strings.Contains(got, "1000 USDT") {
			t.Fatal(tc.limit, got)
		}
	}
	readOnly := connect(t, newFake(), Options{MaxOrderUSDT: big.NewRat(110, 1)}).InitializeResult().Instructions
	if strings.Contains(readOnly, "110 USDT") || !strings.Contains(readOnly, "Trading is off") {
		t.Fatal(readOnly)
	}
}

// check_key_permissions reports the use recorded before its own request and
// warns three days before the 14-day inactivity limit (QW-3).
func TestKeyActivityWarning(t *testing.T) {
	ex := newFake().tradeKey()
	ex.config.IP = ""
	store := keyuse.Open(t.TempDir(), false, "test-key")
	store.Touch(testNow.Add(-12*24*time.Hour), false)
	cs := connect(t, ex, Options{Trading: true, KeyUse: store})
	perms, msg := call[okx.KeyPermissions](t, cs, "check_key_permissions", nil)
	a := perms.Activity
	if msg != "" || a == nil || a.Event != keyuse.SoonEvent || !a.EstimatedExpiry.Equal(testNow.Add(2*24*time.Hour)) {
		t.Fatal(perms, msg)
	}
	ex.config.IP = "203.0.113.9"
	if perms, _ = call[okx.KeyPermissions](t, connect(t, ex, Options{Trading: true, KeyUse: store}), "check_key_permissions", nil); perms.Activity.Event != "" || perms.Activity.EstimatedExpiry != nil {
		t.Fatal(perms.Activity)
	}
	if perms, _ = call[okx.KeyPermissions](t, connect(t, ex, Options{Trading: true}), "check_key_permissions", nil); perms.Activity != nil {
		t.Fatal("activity without a record", perms.Activity)
	}
}
