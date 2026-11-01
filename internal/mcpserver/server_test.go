package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"ro-binance-mcp/internal/binance"
	"ro-binance-mcp/internal/portfolio"
)

type fakeExchange struct {
	mu      sync.Mutex
	perms   binance.KeyPermissions
	calls   map[string]int
	algoErr error
}

func newFake() *fakeExchange {
	return &fakeExchange{perms: binance.KeyPermissions{ReadOnly: true, ReadingEnabled: true}, calls: map[string]int{}}
}

func (f *fakeExchange) count(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[name]++
}

func (f *fakeExchange) callCount(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[name]
}

func (f *fakeExchange) APIRestrictions(context.Context) (binance.KeyPermissions, error) {
	f.count("APIRestrictions")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.perms, nil
}

func (f *fakeExchange) SpotAccount(context.Context) (binance.Account, error) {
	f.count("SpotAccount")
	return binance.Account{Balances: []binance.Balance{{Asset: "BTC", Free: "0.1", Locked: "0.05"}, {Asset: "USDT", Free: "500", Locked: "0"}}}, nil
}

func (f *fakeExchange) FundingAssets(context.Context) ([]binance.Balance, error) {
	f.count("FundingAssets")
	return []binance.Balance{{Asset: "ETH", Free: "2", Locked: "0", Freeze: "0", Withdrawing: "0"}}, nil
}

func (f *fakeExchange) SpotOpenOrders(context.Context) ([]binance.SpotOrder, error) {
	f.count("SpotOpenOrders")
	return []binance.SpotOrder{
		// Limit buy 5% under a 100000 market, a quarter filled.
		{Symbol: "BTCUSDT", OrderID: "1", OrderListID: "-1", Side: "BUY", Type: "LIMIT", Status: "PARTIALLY_FILLED",
			TimeInForce: "GTC", Price: "95000.00", StopPrice: "0.00", OrigQty: "0.002", ExecutedQty: "0.0005", Time: "1761900000000"},
		// Stop-loss leg of an OCO: triggers 10% under a 0.05 BTC market.
		{Symbol: "ETHBTC", OrderID: "2", OrderListID: "3", Side: "SELL", Type: "STOP_LOSS_LIMIT", Status: "NEW",
			TimeInForce: "GTC", Price: "0.044", StopPrice: "0.045", OrigQty: "1", ExecutedQty: "0", Time: "1761950000000"},
	}, nil
}

func (f *fakeExchange) FuturesAccountInfo(context.Context) (binance.FuturesAccount, error) {
	f.count("FuturesAccountInfo")
	return binance.FuturesAccount{TotalWalletBalance: "151.25", TotalUnrealizedProfit: "30", TotalMarginBalance: "180",
		TotalMaintMargin: "9", TotalPositionInitialMargin: "164", AvailableBalance: "16",
		Assets: []binance.FuturesAsset{{Asset: "USDT", WalletBalance: "151.25", MarginBalance: "180"}, {Asset: "BNB", WalletBalance: "0", MarginBalance: "0"}}}, nil
}

func (f *fakeExchange) FuturesPositions(context.Context) ([]binance.FuturesPosition, error) {
	f.count("FuturesPositions")
	return []binance.FuturesPosition{
		{Symbol: "ETHUSDT", PositionSide: "BOTH", PositionAmt: "-0.5", EntryPrice: "2400", MarkPrice: "2300",
			UnrealizedProfit: "50", LiquidationPrice: "2900", Notional: "-1150", MarginAsset: "USDT",
			IsolatedWallet: "0", PositionInitialMargin: "115", ADL: "2"},
		{Symbol: "BTCUSDT", PositionSide: "BOTH", PositionAmt: "0.01", EntryPrice: "100000", MarkPrice: "98000",
			UnrealizedProfit: "-20", LiquidationPrice: "90000", Notional: "980", MarginAsset: "USDT",
			IsolatedWallet: "50", PositionInitialMargin: "49", ADL: "1"},
		// Open orders only, no position.
		{Symbol: "SOLUSDT", PositionSide: "BOTH", PositionAmt: "0", MarkPrice: "150", LiquidationPrice: "0"},
	}, nil
}

func (f *fakeExchange) FuturesOpenOrders(context.Context) ([]binance.FuturesOrder, error) {
	f.count("FuturesOpenOrders")
	return []binance.FuturesOrder{{Symbol: "SOLUSDT", OrderID: "9", Side: "BUY", PositionSide: "BOTH", Type: "LIMIT",
		OrigType: "LIMIT", Status: "NEW", Price: "140", StopPrice: "0", OrigQty: "2", ExecutedQty: "0",
		ReduceOnly: "false", ClosePosition: "false", Time: "1761950000000"}}, nil
}

func (f *fakeExchange) FuturesOpenAlgoOrders(context.Context) ([]binance.FuturesAlgoOrder, error) {
	f.count("FuturesOpenAlgoOrders")
	if f.algoErr != nil {
		return nil, f.algoErr
	}
	return []binance.FuturesAlgoOrder{{Symbol: "ETHUSDT", AlgoID: "2148627", AlgoType: "CONDITIONAL", OrderType: "STOP_MARKET",
		AlgoStatus: "NEW", Side: "BUY", PositionSide: "BOTH", TriggerPrice: "2600", Price: "0", Quantity: "0",
		ClosePosition: "true", WorkingType: "MARK_PRICE", CreateTime: "1761950000000"}}, nil
}

func (f *fakeExchange) Symbols(context.Context) (binance.ExchangeInfo, error) {
	f.count("Symbols")
	return binance.ExchangeInfo{Symbols: []binance.Symbol{
		{Symbol: "BTCUSDT", BaseAsset: "BTC", QuoteAsset: "USDT", Status: "TRADING"},
		{Symbol: "ETHBTC", BaseAsset: "ETH", QuoteAsset: "BTC", Status: "TRADING"},
	}}, nil
}

func (f *fakeExchange) Prices(context.Context) ([]binance.Ticker, error) {
	f.count("Prices")
	return []binance.Ticker{{Symbol: "BTCUSDT", Price: "100000"}, {Symbol: "ETHBTC", Price: "0.05"}}, nil
}

func connect(t *testing.T, ex Exchange, opts Options) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	ss, err := New(ex, opts).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// call returns the decoded structured output, or the tool error text.
func call[T any](t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (T, string) {
	t.Helper()
	var out T
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error %v", name, err)
	}
	if res.IsError {
		var texts []string
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				texts = append(texts, tc.Text)
			}
		}
		return out, strings.Join(texts, "\n")
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: decode structured content: %v", name, err)
	}
	return out, ""
}

func TestToolsAreReadOnlyAndComplete(t *testing.T) {
	cs := connect(t, newFake(), Options{})
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s is not annotated read-only", tool.Name)
		}
		if tool.OutputSchema == nil {
			t.Errorf("%s has no output schema", tool.Name)
		}
	}
	slices.Sort(names)
	want := []string{"check_key_permissions", "get_asset_price", "get_buckets", "get_funding_balances", "get_futures_positions",
		"get_open_orders", "get_portfolio", "get_spot_balances", "get_trade_history"}
	if !slices.Equal(names, want) {
		t.Fatalf("tools %v, want %v", names, want)
	}
}

func TestPortfolioCombinesWalletsAndCaches(t *testing.T) {
	ex := newFake()
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	cs := connect(t, ex, Options{Now: func() time.Time { return now }})

	p, errText := call[portfolio.Portfolio](t, cs, "get_portfolio", nil)
	if errText != "" {
		t.Fatal(errText)
	}
	// 0.15 BTC * 100000 + 500 USDT + 2 ETH * 5000
	if p.TotalEstimatedUSDT != "25500" || len(p.Holdings) != 3 || p.Holdings[0].Asset != "BTC" || p.Holdings[1].Asset != "ETH" {
		t.Fatalf("unexpected portfolio %+v", p)
	}
	if p.Holdings[1].Wallets[0].Wallet != "funding" {
		t.Fatalf("ETH should come from the funding wallet: %+v", p.Holdings[1])
	}

	if _, errText := call[portfolio.Snapshot](t, cs, "get_spot_balances", nil); errText != "" {
		t.Fatal(errText)
	}
	if ex.callCount("APIRestrictions") != 1 || ex.callCount("Symbols") != 1 || ex.callCount("Prices") != 1 {
		t.Fatalf("permission check or market data not cached: %v", ex.calls)
	}
	now = now.Add(pricesTTL)
	if _, errText := call[portfolio.Snapshot](t, cs, "get_funding_balances", nil); errText != "" {
		t.Fatal(errText)
	}
	if ex.callCount("Prices") != 2 || ex.callCount("Symbols") != 1 {
		t.Fatalf("prices not refreshed after TTL: %v", ex.calls)
	}
}

func TestKeyWithWritePermissionIsRefused(t *testing.T) {
	ex := newFake()
	ex.perms = binance.KeyPermissions{ReadingEnabled: true, BlockingPermissions: []string{"enableSpotAndMarginTrading"},
		Summary: "the API key has write permissions enabled (enableSpotAndMarginTrading)"}
	cs := connect(t, ex, Options{})

	for _, tool := range []string{"get_portfolio", "get_spot_balances", "get_funding_balances", "get_open_orders", "get_futures_positions"} {
		_, errText := call[map[string]any](t, cs, tool, nil)
		if !strings.Contains(errText, "refusing to read account data") || !strings.Contains(errText, "enableSpotAndMarginTrading") {
			t.Fatalf("%s: expected refusal, got %q", tool, errText)
		}
	}
	for _, method := range []string{"SpotAccount", "FundingAssets", "SpotOpenOrders", "FuturesAccountInfo", "FuturesPositions",
		"FuturesOpenOrders", "FuturesOpenAlgoOrders"} {
		if ex.callCount(method) != 0 {
			t.Fatalf("account data was read with a write-enabled key: %v", ex.calls)
		}
	}

	// Once the key is fixed on Binance, the next call is re-checked and succeeds.
	ex.mu.Lock()
	ex.perms = binance.KeyPermissions{ReadOnly: true, ReadingEnabled: true}
	ex.mu.Unlock()
	if _, errText := call[portfolio.Portfolio](t, cs, "get_portfolio", nil); errText != "" {
		t.Fatalf("fixed key still refused: %s", errText)
	}
}

func TestMissingCredentialsStillAllowsPrices(t *testing.T) {
	ex := newFake()
	cs := connect(t, ex, Options{CredentialsErr: errors.New("no Binance API key configured: run `ro-binance-mcp setup`")})
	if _, errText := call[map[string]any](t, cs, "get_portfolio", nil); !strings.Contains(errText, "ro-binance-mcp setup") {
		t.Fatalf("expected setup hint, got %q", errText)
	}
	if _, errText := call[binance.KeyPermissions](t, cs, "check_key_permissions", nil); !strings.Contains(errText, "setup") {
		t.Fatalf("expected setup hint, got %q", errText)
	}
	quote, errText := call[PriceQuote](t, cs, "get_asset_price", map[string]any{"asset": " eth "})
	if errText != "" || quote.Asset != "ETH" || quote.PriceUSDT != "5000" || strings.Join(quote.ConversionPath, ">") != "ETH>BTC>USDT" {
		t.Fatalf("price lookup failed: %+v %s", quote, errText)
	}
	if ex.callCount("APIRestrictions") != 0 {
		t.Fatal("key permissions queried without credentials")
	}
}

func TestAssetPriceRejectsBadInput(t *testing.T) {
	cs := connect(t, newFake(), Options{})
	for _, asset := range []string{"", "BTC/USDT", "BTC&x=1", strings.Repeat("A", 21)} {
		if _, errText := call[PriceQuote](t, cs, "get_asset_price", map[string]any{"asset": asset}); errText == "" {
			t.Errorf("asset %q accepted", asset)
		}
	}
	if _, errText := call[PriceQuote](t, cs, "get_asset_price", map[string]any{"asset": "NOPE"}); !strings.Contains(errText, "no USDT price") {
		t.Errorf("unknown asset: %q", errText)
	}
}

func TestHideAmountsOption(t *testing.T) {
	cs := connect(t, newFake(), Options{HideAmounts: true})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_portfolio"})
	if err != nil || res.IsError {
		t.Fatalf("get_portfolio failed: %v %+v", err, res)
	}
	raw, _ := json.Marshal(res)
	for _, leak := range []string{"0.15", "\"500\"", "25500", "15000"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("amount %s visible with HideAmounts: %s", leak, raw)
		}
	}
	if !strings.Contains(string(raw), "allocation_pct") {
		t.Fatalf("allocation missing: %s", raw)
	}
}

func TestOpenOrdersAddMarketContext(t *testing.T) {
	cs := connect(t, newFake(), Options{})
	out, errText := call[SpotOpenOrders](t, cs, "get_open_orders", nil)
	if errText != "" {
		t.Fatal(errText)
	}
	if out.Count != 2 || len(out.Orders) != 2 {
		t.Fatalf("orders %+v", out)
	}
	// Newest first.
	stop, limit := out.Orders[0], out.Orders[1]
	if limit.Symbol != "BTCUSDT" || limit.BaseAsset != "BTC" || limit.QuoteAsset != "USDT" || limit.StopPrice != "" ||
		*limit.MarketPrice != "100000" || *limit.DistancePct != "-5" || *limit.FilledPct != "25" ||
		*limit.RemainingValueUSDT != "142.5" || limit.OrderListID != "" || limit.CreatedAt != "2025-10-31T08:40:00Z" {
		t.Fatalf("limit order %+v", limit)
	}
	// The stop price, not the limit price, is the distance reference; the
	// value is converted from BTC to USDT.
	if stop.Symbol != "ETHBTC" || stop.StopPrice != "0.045" || *stop.DistancePct != "-10" ||
		*stop.RemainingValueUSDT != "4500" || stop.OrderListID != "3" {
		t.Fatalf("stop order %+v", stop)
	}
	if out.TotalRemainingUSDT != "4642.5" {
		t.Fatalf("total %s", out.TotalRemainingUSDT)
	}
}

func TestFuturesPositionsAndOrders(t *testing.T) {
	ex := newFake()
	cs := connect(t, ex, Options{})
	out, errText := call[FuturesOverview](t, cs, "get_futures_positions", nil)
	if errText != "" {
		t.Fatal(errText)
	}
	if out.Account.MarginRatioPct == nil || *out.Account.MarginRatioPct != "5" || len(out.Account.Assets) != 1 || len(out.Warnings) != 0 {
		t.Fatalf("account %+v warnings %v", out.Account, out.Warnings)
	}
	if len(out.Positions) != 2 {
		t.Fatalf("positions %+v", out.Positions)
	}
	long, short := out.Positions[0], out.Positions[1]
	// Long BTC: entry 100000, mark 98000, liquidation 90000, 980 notional on 49 margin.
	if long.Symbol != "BTCUSDT" || long.Direction != "LONG" || long.MarginMode != "isolated" || long.Size != "0.01" ||
		*long.PriceMovePct != "-2" || *long.LiquidationDistancePct != "8.16" || *long.EffectiveLeverage != "20" ||
		*long.PnLPctOfMargin != "-40.82" {
		t.Fatalf("long %+v", long)
	}
	// Short ETH: entry 2400, mark 2300 (in its favour), liquidation 2900 above.
	if short.Symbol != "ETHUSDT" || short.Direction != "SHORT" || short.MarginMode != "cross" || short.Size != "0.5" ||
		short.Notional != "1150" || *short.PriceMovePct != "4.17" || *short.LiquidationDistancePct != "26.09" ||
		*short.EffectiveLeverage != "10" || *short.PnLPctOfMargin != "43.48" || short.ADLRank != "2" {
		t.Fatalf("short %+v", short)
	}
	if len(out.OpenOrders) != 2 {
		t.Fatalf("orders %+v", out.OpenOrders)
	}
	sl, entry := out.OpenOrders[0], out.OpenOrders[1]
	if sl.Source != "conditional" || sl.Symbol != "ETHUSDT" || sl.Type != "STOP_MARKET" || sl.TriggerPrice != "2600" ||
		sl.Price != "" || sl.Quantity != "" || !sl.ClosePosition || *sl.DistancePct != "13.04" {
		t.Fatalf("stop-loss %+v", sl)
	}
	// SOL has orders but no position: its mark price still comes from positionRisk.
	if entry.Source != "order" || entry.Symbol != "SOLUSDT" || entry.Price != "140" || entry.TriggerPrice != "" ||
		*entry.MarkPrice != "150" || *entry.DistancePct != "-6.67" || entry.ReduceOnly {
		t.Fatalf("entry order %+v", entry)
	}
}

func TestFuturesConditionalOrderFailureIsAWarning(t *testing.T) {
	ex := newFake()
	ex.algoErr = errors.New("/fapi/v1/openAlgoOrders: HTTP 404, Binance error code 0")
	cs := connect(t, ex, Options{})
	out, errText := call[FuturesOverview](t, cs, "get_futures_positions", nil)
	if errText != "" {
		t.Fatal(errText)
	}
	if len(out.Positions) != 2 || len(out.OpenOrders) != 1 || len(out.Warnings) != 1 ||
		!strings.Contains(out.Warnings[0], "stop-loss / take-profit") {
		t.Fatalf("expected positions with a warning, got %+v", out)
	}
}

func TestHideAmountsOnOrdersAndPositions(t *testing.T) {
	cs := connect(t, newFake(), Options{HideAmounts: true})
	for _, tool := range []string{"get_open_orders", "get_futures_positions"} {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool})
		if err != nil || res.IsError {
			t.Fatalf("%s failed: %v %+v", tool, err, res)
		}
		raw, _ := json.Marshal(res)
		for _, leak := range []string{"0.002", "142.5", "4642.5", "151.25", "1150", "\"0.5\"", "\"115\"", "\"-20\""} {
			if strings.Contains(string(raw), leak) {
				t.Fatalf("%s: amount %s visible with HideAmounts: %s", tool, leak, raw)
			}
		}
		if !strings.Contains(string(raw), "distance_from") {
			t.Fatalf("%s: distances missing: %s", tool, raw)
		}
	}
}
