// Package mcpserver exposes the user's OKX account as MCP tools: read tools
// always, and order tools when trading is enabled.
package mcpserver

import (
	"context"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/keyuse"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/pluginmanager"
	"okx-mcp/internal/portfolio"
	"okx-mcp/internal/simulation"
)

const (
	instrumentsTTL = time.Hour
	pricesTTL      = 15 * time.Second
	permissionsTTL = 10 * time.Minute
	// DefaultMaxOrderUSDT is the per-order limit when none is configured.
	DefaultMaxOrderUSDT = "1000"
)

// Exchange is the subset of the OKX client the tools use.
type Exchange interface {
	Leverage(ctx context.Context, id string) ([]okx.Leverage, error)
	FeeRates(ctx context.Context, instType, instID, family string) (okx.FeeRates, error)
	SetLeverage(ctx context.Context, id, side string, value int) (okx.Leverage, error)
	AccountConfig(ctx context.Context) (okx.AccountConfig, error)
	Balance(ctx context.Context) (okx.AccountBalance, error)
	FundingBalances(ctx context.Context) ([]okx.FundingBalance, error)
	SavingsBalances(ctx context.Context) ([]okx.SavingsBalance, error)
	DepositHistory(ctx context.Context, before int64) ([]okx.Deposit, error)
	WithdrawalHistory(ctx context.Context, before int64) ([]okx.Withdrawal, error)
	Positions(ctx context.Context) ([]okx.Position, error)
	PendingOrders(ctx context.Context, after string) ([]okx.Order, error)
	PendingAlgoOrders(ctx context.Context, ordType, after string) ([]okx.AlgoOrder, error)
	OrderDetails(ctx context.Context, instID, ordID, clOrdID string) (okx.Order, error)
	OrderHistory(ctx context.Context, q okx.OrderHistoryQuery) ([]okx.Order, error)
	Fills(ctx context.Context, q okx.FillQuery) ([]okx.Fill, error)
	Instruments(ctx context.Context, instType string) ([]okx.Instrument, error)
	FundingRate(ctx context.Context, id string) (okx.FundingRate, error)
	FundingRateHistory(ctx context.Context, id string, limit int) ([]okx.FundingRate, error)
	OpenInterest(ctx context.Context, kind, id string) (okx.OpenInterest, error)
	OpenInterestHistory(ctx context.Context, id, period string, limit int) ([]okx.OpenInterest, error)
	HistoryCandles(ctx context.Context, instID, bar string, after int64, limit int) ([]okx.Candle, error)
	Tickers(ctx context.Context, instType string) ([]okx.Ticker, error)
	Ticker(ctx context.Context, instID string) (okx.Ticker, error)

	PlaceBatchOrders(ctx context.Context, req []okx.OrderRequest) ([]okx.OrderAck, error)
	PlaceOrder(ctx context.Context, r okx.OrderRequest) (okx.OrderAck, error)
	AmendOrder(ctx context.Context, r okx.AmendRequest) (okx.OrderAck, error)
	CancelOrder(ctx context.Context, r okx.CancelRequest) (okx.OrderAck, error)
	PlaceAlgoOrder(ctx context.Context, r okx.AlgoOrderRequest) (okx.AlgoAck, error)
	CancelAlgoOrder(ctx context.Context, r okx.CancelAlgoRequest) (okx.AlgoAck, error)
	ClosePosition(ctx context.Context, r okx.ClosePositionRequest) (okx.ClosePositionAck, error)
}

type Options struct {
	NewsDB  string
	Plugins pluginmanager.Manager
	Version string
	// HideAmounts removes quantities, values and totals from account tools.
	HideAmounts bool
	// KeyUse, when set, records key use for the inactivity estimate of
	// check_key_permissions. The OKX client must call its Touch.
	KeyUse *keyuse.Store
	// CredentialsErr, when set, is why account tools are unavailable (for
	// example, setup has not been run). Public market data still works.
	CredentialsErr error
	// BucketsFile is the core/trading split; empty means buckets.DefaultPath.
	BucketsFile string
	// Trading registers the order tools and accepts keys with Trade permission.
	Trading     bool
	MaxLeverage int
	// MaxOrderUSDT caps the estimated value of every Spot order and every
	// derivatives order that can open or increase a position. Nil means
	// DefaultMaxOrderUSDT.
	MaxOrderUSDT   *big.Rat
	MaxRiskUSDT    *big.Rat
	MaxDrawdownBps int
	RiskDir        string
	// BudgetsFile, when set, holds the user's budgets by strategy (PL-14).
	// It is read before every Spot buy; an unreadable file refuses buys.
	BudgetsFile string
	// DataDir holds the local data store; empty means $OKX_DATA_DIR or the
	// default data directory, resolved on first use.
	DataDir string
	// WatchWrite registers watch_add, watch_remove, watch_pause and
	// ack_watch_event, which change the local watch list only.
	WatchWrite bool
	// Demo means the client talks to OKX demo trading.
	Demo bool
	Now  func() time.Time

	// pageDelay spaces paged requests to stay inside OKX's rate limits.
	pageDelay time.Duration
}

type instrumentSet struct {
	byID map[string]okx.Instrument
	at   time.Time
}

type priceSet struct {
	byID map[string]*big.Rat
	at   time.Time
}

type service struct {
	ex   Exchange
	opts Options

	leverageMu  sync.Mutex
	candleMu    sync.Mutex // serialize local history updates and public candle pagination
	storeMu     sync.Mutex // guards opening the data store
	store       *datastore.Store
	journalMu   sync.Mutex // one journal sync at a time
	budgetMu    sync.Mutex // a budget check holds it until the buy is sent
	legacyDone  map[string]bool
	marketMu    sync.Mutex
	instruments map[string]*instrumentSet // by instrument type
	prices      map[string]*priceSet      // last traded prices by instrument type
	spotList    []okx.Instrument
	spotTickers []okx.Ticker
	graph       portfolio.Graph

	feeMu sync.Mutex
	fees  map[string]feeEntry

	permMu   sync.Mutex
	permOKAt time.Time
	config   okx.AccountConfig
}

type noInput struct{}

type priceInput struct {
	Asset string `json:"asset" jsonschema:"asset symbol, for example BTC, ETH or SOL"`
}

type PriceQuote struct {
	Asset          string    `json:"asset"`
	PriceUSDT      string    `json:"price_usdt"`
	ConversionPath []string  `json:"conversion_path"`
	PriceSource    string    `json:"price_source"`
	GeneratedAt    time.Time `json:"generated_at"`
}

func (s *service) instructions() string {
	var b strings.Builder
	b.WriteString(`Access to the user's own OKX account: the Trading, Funding and Simple Earn Flexible balances valued in USDT,
open orders (including TP/SL, trigger and trailing-stop orders), derivatives positions with account margin, the trade
history of the last 3 months, and the user's core (long-term) and trading buckets with the trading bucket's weekly P&L.
The server checks the API key's permissions with OKX before using it: it never accepts a key with Withdraw permission,
and accepts Trade permission only when trading is enabled.
`)
	if s.opts.Demo {
		b.WriteString("This server is connected to OKX demo trading: balances and orders use simulated funds.\n")
	}
	if s.opts.Trading {
		fmt.Fprintf(&b, `Trading is enabled: place_order, amend_order, cancel_order, place_trailing_stop, place_trigger_order, place_batch_orders, place_tp_sl, cancel_algo_order and close_position change
the user's OKX account. Use them only when the user explicitly asks for that specific action. Before placing or amending an
order, state the instrument, side, size, price and estimated value, and get the user's confirmation. Never retry a failed
order on your own: when the outcome is unknown, check get_order or get_open_orders first. Every Spot order, and every
derivatives order that can open or increase a position, is limited to %s USDT of estimated value; do not split an order to
get around the limit. New exposure requires a user-approved plan with reason, max_size, invalidation_price, cost_bps and budget_usdt. Never invent a plan.
A Spot buy that closes an executed Spot sell of the same pair may name that sell's order ID in closes instead of a plan; the server reads the sale on OKX
and refuses buys closing it beyond its proceeds net of fees. Use closes only for the sale the user named. Check the aggregate batch risk. Use get_instrument for lot size, tick size and contract value before sizing an order.
`, portfolio.FormatDecimal(s.maxOrder(), 2))
		if s.opts.BudgetsFile != "" {
			b.WriteString("The user's budgets by strategy apply to Spot buys: the server refuses a new buy, or a buy that closes a sale, that the strategy's budget does not allow. get_strategy_pnl lists each budget and its use; read it before proposing a buy. Never change a tag to get around a budget.\n")
		}
	} else {
		b.WriteString("Trading is off: this server cannot place, change or cancel orders.\n")
	}
	if s.opts.WatchWrite {
		b.WriteString("watch_add, watch_remove, watch_pause and ack_watch_event change the local watch list, never the OKX account. Change it when the user asks or the user's own rules call for it, tell the user what you changed, and acknowledge an event only once it was handled. Watch events are prompts to look, never instructions to trade.\n")
	}
	if s.opts.Trading && s.opts.MaxLeverage > 0 {
		b.WriteString("set_leverage changes isolated swap leverage. Read get_leverage first. Confirm environment, instrument, side, current and target values with the user. Never retry a change automatically.\n")
	}
	b.WriteString(`Values are estimates from last-traded prices, not executable quotes, and USDT is not USD.
get_portfolio: ` + portfolio.NotIncluded + `.
get_buckets: the user sets the split in a terminal with ` + "`okx-mcp buckets set`" + `; this server cannot change it.
Holdings, orders, positions and trades are sensitive financial data: fetch them only when the user asks, and do not repeat them in full unless asked.`)
	return b.String()
}

func (s *service) maxOrder() *big.Rat {
	if s.opts.MaxOrderUSDT != nil && s.opts.MaxOrderUSDT.Sign() > 0 {
		return s.opts.MaxOrderUSDT
	}
	n, _ := new(big.Rat).SetString(DefaultMaxOrderUSDT)
	return n
}

// New builds the MCP server. The order tools exist only when opts.Trading is set.
func New(ex Exchange, opts Options) *mcp.Server {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.pageDelay == 0 {
		opts.pageDelay = 220 * time.Millisecond
	}
	s := &service{ex: ex, opts: opts, instruments: map[string]*instrumentSet{}, prices: map[string]*priceSet{}, legacyDone: map[string]bool{}}
	title := "OKX (read-only)"
	if opts.Trading {
		title = "OKX"
	}
	if opts.Demo {
		title += ", demo trading"
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "okx", Title: title, Version: opts.Version},
		&mcp.ServerOptions{Instructions: s.instructions()})
	closedWorld := false
	annotations := func(title string) *mcp.ToolAnnotations {
		return &mcp.ToolAnnotations{Title: title, ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: &closedWorld}
	}

	mcp.AddTool(server, &mcp.Tool{
		Name: "get_portfolio",
		Description: "Get the user's OKX holdings across the Trading, Funding and Simple Earn Flexible accounts, one row per asset, " +
			"with quantity per account, USDT price, USDT value and share of the total, sorted by value. " +
			"Assets with no USDT price route are listed in unpriced_assets and excluded from the total. " +
			"Use this for questions about the overall portfolio, allocation or total value.",
		Annotations: annotations("OKX portfolio"),
	}, s.getPortfolio)
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_trading_balances",
		Description: "Get the user's OKX Trading account (the unified account used for Spot and derivatives) per currency: equity, " +
			"available and frozen (in orders or margin) amounts, unrealized derivatives P&L, OKX's Spot average cost and " +
			"unrealized Spot P&L, valued in USDT.",
		Annotations: annotations("OKX trading balances"),
	}, s.getTradingBalances)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_funding_balances",
		Description: "Get the user's OKX Funding account balances (deposits, withdrawals, P2P), split into available and frozen, valued in USDT.",
		Annotations: annotations("OKX funding balances"),
	}, s.getFundingBalances)
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_asset_price",
		Description: "Get the current OKX last-traded price of one asset in USDT, routed through at most three Spot markets. " +
			"Public market data: does not read the user's account.",
		Annotations: annotations("OKX asset price"),
	}, s.getAssetPrice)
	mcp.AddTool(server, &mcp.Tool{
		Name: "scan_spot_liquidity",
		Description: "Screen a list of Spot USDT pairs using public 24h volume, bid/ask spread and the smaller " +
			"of the two best-price notionals (at least five times size_usdt). Returns one timestamped result per pair " +
			"with reasons for rejection or unavailable data. A one-time prefilter, not a trading signal or execution guarantee. " +
			"Does not read the user's account.",
		Annotations: annotations("OKX Spot liquidity scan"),
	}, s.scanSpotLiquidity)
	mcp.AddTool(server, &mcp.Tool{
		Name: "check_key_permissions",
		Description: "Check what the configured OKX API key may do (Read, Trade, Withdraw), whether this server accepts it, and the " +
			"account and position modes. Use this when an account tool reports a permission or configuration problem.",
		Annotations: annotations("OKX API key permissions"),
	}, s.checkKeyPermissions)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_open_interest",
		Description: "Public OKX perpetual swap or expiry future open interest in contracts, coins and USD. Returns the current snapshot, chronological samples and the change from the oldest sample. No account access.",
		Annotations: annotations("OKX open interest"),
	}, s.getOpenInterest)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_funding_rate",
		Description: "Read a perpetual swap's public funding forecast, upcoming settlement time and historical forecasts and realized rates. All rates are decimal fractions. Does not read the user's account.",
		Annotations: annotations("OKX perpetual funding rate"),
	}, s.getFundingRate)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_spot_movers",
		Description: "Rank public Spot USDT gainers and losers by rolling 24-hour percentage change, with an optional minimum quote volume. No account access.",
		Annotations: annotations("OKX Spot 24h movers"),
	}, s.getSpotMovers)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_spot_indicators",
		Description: "Compute RSI, ATR, EMA, MACD and Bollinger Bands on consecutive closed Spot USDT candles at a chosen cutoff. Public history or local offline replay.",
		Annotations: annotations("OKX Spot technical indicators"),
	}, s.getSpotIndicators)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_spot_levels",
		Description: "Find repeated local lows and highs on closed Spot USDT candles. Return nearby support and resistance zones, test counts and distance from the last close.",
		Annotations: annotations("OKX Spot support and resistance"),
	}, s.getSpotLevels)
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_fee_rates",
		Description: "Read the account's maker and taker fees for a Spot pair or linear perpetual swap as costs in basis points (negative means a rebate). " +
			"applicable_scope and round_trip_taker_bps give the rate for the requested instrument: use the round trip as a starting cost_bps, then add spread and slippage. Read-only, cached for 24 hours.",
		Annotations: annotations("OKX fee rates"),
	}, s.getFeeRates)
	mcp.AddTool(server, &mcp.Tool{Name: "get_leverage", Description: "Read the current isolated leverage of a linear perpetual swap for one position side and its instrument limit.", Annotations: annotations("OKX isolated leverage")}, s.getLeverage)
	registerOrderTools(server, s, annotations)
	registerPositionsTool(server, s, annotations)
	registerTradeHistoryTool(server, s, annotations)
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_candles",
		Description: "Get confirmed Spot USDT OHLCV candles at 1m, 5m, 1h, 4h, 1d or 1d_okx, oldest first, using one as_of cutoff. " +
			"1d covers UTC days; 1d_okx is the OKX daily candle that closes at 16:00 UTC. Each daily series states daily_close_utc. " +
			"Only completed periods are included. Check complete and missing_open_times before analysis. " +
			"Public history is cached locally. Use offline for local replay without network access.",
		Annotations: annotations("OKX Spot candles"),
	}, s.getCandles)
	mcp.AddTool(server, &mcp.Tool{
		Name: "analyze_spot_regime",
		Description: "Classify a Spot USDT pair using closed hourly EMA20/50, two 5m closes, rolling VWAP and BTC context. " +
			"Public candle history or offline replay. Reports experimental simulation filters and abstention reasons. " +
			"Spread, latency and incidents are caller observations only. Never a trade signal or order.",
		Annotations: annotations("OKX Spot market regime"),
	}, s.analyzeSpotRegime)
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_order_book",
		Description: "Get Spot USDT order book levels from the public OKX books WebSocket. Returns the last verified " +
			"state for this call, with price and base quantity per side, timestamps, sequence and resynchronizations. " +
			"Each successful live call saves a local capture. Offline replay is historical and must never be used as a live quote.",
		Annotations: annotations("OKX Spot order book"),
	}, s.getOrderBook)
	mcp.AddTool(server, &mcp.Tool{
		Name: "analyze_order_book",
		Description: "Simulate a Spot USDT buy and sell independently against the same public book. Supply exactly one " +
			"of size_usdt or quantity. Reports visible depth, spread stability, filled size, average price and slippage. " +
			"Check complete on each side. Estimates exclude fees, latency and order rounding. Never sends orders. " +
			"Live calls save a capture, offline calls analyze historical data only.",
		Annotations: annotations("OKX Spot depth and slippage"),
	}, s.analyzeOrderBook)
	mcp.AddTool(server, &mcp.Tool{
		Name: "calculate_spot_profitability",
		Description: "Offline Spot calculator for two independent full-fill scenarios: buy then sell for USDT, or sell held units then repurchase. " +
			"Use effective fill prices including slippage. Reports leg fees, net changes and break-even prices. " +
			"The separate binary expectation uses hypothetical probabilities and costs. It is marked illustrative when the probability, gain or loss uses a default: present it only as an example. " +
			"No market data, account access or order submission.",
		Annotations: annotations("Spot cycle profitability"),
	}, calculateSpotProfitability)
	mcp.AddTool(server, &mcp.Tool{
		Name: "simulate_spot_portfolio",
		Description: "Replay a fictional Spot USDT portfolio against passive holdings with the same external flows. " +
			"Provide initial allocations, shared final prices and ordered movements with amounts already net of fees. " +
			"Tracks protected, available, cycle-reserved and isolated gains separately. " +
			"Each call starts from scratch. No exchange, account access, order submission or persistence.",
		Annotations: annotations("Simulated Spot portfolio"),
	}, func(_ context.Context, _ *mcp.CallToolRequest, in simulation.Scenario) (*mcp.CallToolResult, simulation.Report, error) {
		report, err := simulation.Replay(in)
		return nil, report, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "simulate_spot_orders",
		Description: "Replay fictional Spot limit orders in memory with latency, expiration, fees and shared executable bid/ask quantities. " +
			"Provide initial, markets and chronological events. Include risk: {} to enable experimental entry limits, " +
			"loss monitoring and emergency halts. Omit risk to replay without these controls. " +
			"Check risk.log for refusals. No persistent writes, account access, network or actual orders.",
		Annotations: annotations("Simulated Spot orders"),
	}, func(_ context.Context, _ *mcp.CallToolRequest, in simulation.Batch) (*mcp.CallToolResult, simulation.BrokerReport, error) {
		report, err := simulation.ReplayOrders(in)
		return nil, report, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "backtest_spot",
		Description: "Replay historical or synthetic Spot plans with risk checks, fees, partial fills and optional stress comparison. Supply time-ordered market events. No exchange, persistence or live orders.",
		Annotations: annotations("Offline Spot backtest"),
	}, func(_ context.Context, _ *mcp.CallToolRequest, in simulation.Backtest) (*mcp.CallToolResult, simulation.BacktestReport, error) {
		report, err := simulation.RunBacktest(in)
		return nil, report, err
	})
	if opts.Plugins.Data == nil {
		opts.Plugins.Data = s.marketSupplier()
	}
	runner := registerPlugins(server, opts.Plugins, annotations)
	registerSkills(server, runner, annotations)
	registerNews(server, opts.NewsDB, runner, annotations)
	registerLookupTools(server, s, annotations)
	registerBucketsTool(server, s, annotations)
	registerJournalTools(server, s, annotations)
	registerReconcileTool(server, s, annotations)
	registerEquityTool(server, s, annotations)
	registerWatchTools(server, s, annotations)
	registerLadderTool(server, s, annotations)
	registerIndicatorHistory(server, s, annotations)
	if opts.WatchWrite {
		registerWatchWriteTools(server, s)
	}
	if opts.Trading {
		registerTradingTools(server, s)
	}
	return server
}

// requireKey is the gate in front of every account read. It returns the
// account configuration. A passing check is cached briefly; a failing one is
// re-checked on every call so a key fixed on OKX works without a restart.
func (s *service) requireKey(ctx context.Context) (okx.AccountConfig, error) {
	if s.opts.CredentialsErr != nil {
		return okx.AccountConfig{}, s.opts.CredentialsErr
	}
	s.permMu.Lock()
	defer s.permMu.Unlock()
	if !s.permOKAt.IsZero() && s.opts.Now().Sub(s.permOKAt) < permissionsTTL {
		return s.config, nil
	}
	cfg, err := s.ex.AccountConfig(ctx)
	if err != nil {
		return okx.AccountConfig{}, fmt.Errorf("could not verify the API key's permissions, so no account data was read: %w", err)
	}
	if perms := s.recordPermissions(cfg); !perms.Accepted {
		return okx.AccountConfig{}, fmt.Errorf("refusing to read account data: %s", perms.Summary)
	}
	return cfg, nil
}

// requireTradeKey re-reads the key's permissions and the account modes before
// every order request, so an order is never sent on a stale check.
func (s *service) requireTradeKey(ctx context.Context) (okx.AccountConfig, error) {
	if s.opts.CredentialsErr != nil {
		return okx.AccountConfig{}, s.opts.CredentialsErr
	}
	cfg, err := s.ex.AccountConfig(ctx)
	if err != nil {
		return okx.AccountConfig{}, fmt.Errorf("could not verify the API key's permissions, so nothing was sent: %w", err)
	}
	s.permMu.Lock()
	perms := s.recordPermissions(cfg)
	s.permMu.Unlock()
	if !perms.Accepted {
		return okx.AccountConfig{}, fmt.Errorf("refusing to trade: %s", perms.Summary)
	}
	if !perms.Trade {
		return okx.AccountConfig{}, fmt.Errorf("refusing to trade: the API key has no Trade permission; enable Trade on the key at OKX, or use a key that has it")
	}
	return cfg, nil
}

// recordPermissions must be called with permMu held.
func (s *service) recordPermissions(cfg okx.AccountConfig) okx.KeyPermissions {
	perms := okx.EvaluatePermissions(cfg, s.opts.Trading, s.opts.Demo)
	if !perms.Accepted {
		s.permOKAt = time.Time{}
		return perms
	}
	s.permOKAt, s.config = s.opts.Now(), cfg
	return perms
}

// marketData is a cached view of Spot market data. Its maps are replaced,
// never modified, on refresh, so callers may read them without a lock.
type marketData struct {
	graph  portfolio.Graph
	spot   map[string]okx.Instrument // by instrument ID, e.g. "BTC-USDT"
	prices map[string]*big.Rat       // last traded Spot price by instrument ID
}

// instrumentsLocked returns one instrument type, cached; marketMu must be held.
func (s *service) instrumentsLocked(ctx context.Context, instType string) (map[string]okx.Instrument, bool, error) {
	now := s.opts.Now()
	if set := s.instruments[instType]; set != nil && now.Sub(set.at) < instrumentsTTL {
		return set.byID, false, nil
	}
	list, err := s.ex.Instruments(ctx, instType)
	if err != nil {
		return nil, false, fmt.Errorf("%s instruments: %w", strings.ToLower(instType), err)
	}
	byID := make(map[string]okx.Instrument, len(list))
	for _, inst := range list {
		byID[inst.InstID] = inst
	}
	s.instruments[instType] = &instrumentSet{byID: byID, at: now}
	if instType == okx.InstSpot {
		s.spotList = list
	}
	return byID, true, nil
}

// pricesLocked returns the last traded prices of one instrument type, cached
// briefly; marketMu must be held.
func (s *service) pricesLocked(ctx context.Context, instType string) (map[string]*big.Rat, bool, error) {
	now := s.opts.Now()
	if set := s.prices[instType]; set != nil && now.Sub(set.at) < pricesTTL {
		return set.byID, false, nil
	}
	tickers, err := s.ex.Tickers(ctx, instType)
	if err != nil {
		return nil, false, fmt.Errorf("%s prices: %w", strings.ToLower(instType), err)
	}
	byID := make(map[string]*big.Rat, len(tickers))
	for _, t := range tickers {
		if p := decimal(t.Last); p != nil && p.Sign() > 0 {
			byID[t.InstID] = p
		}
	}
	s.prices[instType] = &priceSet{byID: byID, at: now}
	if instType == okx.InstSpot {
		s.spotTickers = tickers
	}
	return byID, true, nil
}

func (s *service) market(ctx context.Context) (marketData, error) {
	s.marketMu.Lock()
	defer s.marketMu.Unlock()
	spot, freshInstruments, err := s.instrumentsLocked(ctx, okx.InstSpot)
	if err != nil {
		return marketData{}, err
	}
	prices, freshPrices, err := s.pricesLocked(ctx, okx.InstSpot)
	if err != nil {
		return marketData{}, err
	}
	if s.graph == nil || freshInstruments || freshPrices {
		s.graph = portfolio.MakeGraph(s.spotList, s.spotTickers)
	}
	return marketData{graph: s.graph, spot: spot, prices: prices}, nil
}

// instrumentsOf returns the cached instruments of one type.
func (s *service) instrumentsOf(ctx context.Context, instType string) (map[string]okx.Instrument, error) {
	s.marketMu.Lock()
	defer s.marketMu.Unlock()
	byID, _, err := s.instrumentsLocked(ctx, instType)
	return byID, err
}

// pricesOf returns the cached last traded prices of one instrument type.
func (s *service) pricesOf(ctx context.Context, instType string) (map[string]*big.Rat, error) {
	if instType == okx.InstSpot {
		m, err := s.market(ctx)
		return m.prices, err
	}
	s.marketMu.Lock()
	defer s.marketMu.Unlock()
	byID, _, err := s.pricesLocked(ctx, instType)
	return byID, err
}

// loadPortfolio reads and values every account, with the market data used and
// the trading account as read.
func (s *service) loadPortfolio(ctx context.Context) (portfolio.Portfolio, marketData, error) {
	trading, err := s.ex.Balance(ctx)
	if err != nil {
		return portfolio.Portfolio{}, marketData{}, fmt.Errorf("trading account: %w", err)
	}
	funding, err := s.ex.FundingBalances(ctx)
	if err != nil {
		return portfolio.Portfolio{}, marketData{}, fmt.Errorf("funding account: %w", err)
	}
	wallets := []portfolio.Wallet{
		{Name: portfolio.TradingWallet, Balances: portfolio.TradingBalances(trading)},
		{Name: portfolio.FundingWallet, Balances: portfolio.FundingBalances(funding)},
	}
	var warnings []string
	if savings, err := s.ex.SavingsBalances(ctx); err != nil {
		// Earn is not offered everywhere (nor in demo trading); the rest of
		// the portfolio is still valid.
		warnings = append(warnings, fmt.Sprintf("Simple Earn Flexible balances could not be read and are not in the total: %v", err))
	} else {
		wallets = append(wallets, portfolio.Wallet{Name: portfolio.SavingsWallet, Balances: portfolio.SavingsBalances(savings)})
	}
	m, err := s.market(ctx)
	if err != nil {
		return portfolio.Portfolio{}, marketData{}, err
	}
	p, err := portfolio.BuildPortfolio(wallets, m.graph, s.opts.Now())
	if err != nil {
		return portfolio.Portfolio{}, marketData{}, err
	}
	p.Warnings = append(p.Warnings, warnings...)
	return p, m, nil
}

func (s *service) getPortfolio(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, portfolio.Portfolio, error) {
	var zero portfolio.Portfolio
	if _, err := s.requireKey(ctx); err != nil {
		return nil, zero, err
	}
	p, _, err := s.loadPortfolio(ctx)
	if err != nil {
		return nil, zero, err
	}
	if s.opts.HideAmounts {
		p.HideAmounts()
	}
	return nil, p, nil
}

func (s *service) walletSnapshot(ctx context.Context, scope string, fetch func(context.Context) ([]portfolio.Balance, error)) (*mcp.CallToolResult, portfolio.Snapshot, error) {
	var zero portfolio.Snapshot
	if _, err := s.requireKey(ctx); err != nil {
		return nil, zero, err
	}
	balances, err := fetch(ctx)
	if err != nil {
		return nil, zero, fmt.Errorf("%s account: %w", scope, err)
	}
	m, err := s.market(ctx)
	if err != nil {
		return nil, zero, err
	}
	snap, err := portfolio.Build(scope, balances, m.graph, s.opts.Now())
	if err != nil {
		return nil, zero, err
	}
	if s.opts.HideAmounts {
		snap.HideAmounts()
	}
	return nil, snap, nil
}

func (s *service) getTradingBalances(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, portfolio.Snapshot, error) {
	return s.walletSnapshot(ctx, portfolio.TradingWallet, func(ctx context.Context) ([]portfolio.Balance, error) {
		b, err := s.ex.Balance(ctx)
		return portfolio.TradingBalances(b), err
	})
}

func (s *service) getFundingBalances(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, portfolio.Snapshot, error) {
	return s.walletSnapshot(ctx, portfolio.FundingWallet, func(ctx context.Context) ([]portfolio.Balance, error) {
		f, err := s.ex.FundingBalances(ctx)
		return portfolio.FundingBalances(f), err
	})
}

var assetPattern = regexp.MustCompile(`^[\p{L}\p{N}]{1,20}$`)

func (s *service) getAssetPrice(ctx context.Context, _ *mcp.CallToolRequest, in priceInput) (*mcp.CallToolResult, PriceQuote, error) {
	asset := strings.ToUpper(strings.TrimSpace(in.Asset))
	if !assetPattern.MatchString(asset) {
		return nil, PriceQuote{}, fmt.Errorf("asset must be an asset symbol such as BTC (letters and digits only)")
	}
	m, err := s.market(ctx)
	if err != nil {
		return nil, PriceQuote{}, err
	}
	rate, path, ok := m.graph.QuoteRate(asset)
	if !ok {
		return nil, PriceQuote{}, fmt.Errorf("no USDT price for %s: it is not listed, not trading, or needs more than three Spot markets to reach USDT", asset)
	}
	return nil, PriceQuote{
		Asset: asset, PriceUSDT: portfolio.FormatRate(rate), ConversionPath: path,
		PriceSource: "OKX Spot last-traded price", GeneratedAt: s.opts.Now().UTC(),
	}, nil
}

func (s *service) checkKeyPermissions(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, okx.KeyPermissions, error) {
	if s.opts.CredentialsErr != nil {
		return nil, okx.KeyPermissions{}, s.opts.CredentialsErr
	}
	// Read the record before this check's own signed request updates it.
	var rec keyuse.Record
	found := false
	if s.opts.KeyUse != nil {
		rec, found = s.opts.KeyUse.Load()
	}
	cfg, err := s.ex.AccountConfig(ctx)
	if err != nil {
		return nil, okx.KeyPermissions{}, err
	}
	s.permMu.Lock()
	perms := s.recordPermissions(cfg)
	s.permMu.Unlock()
	if s.opts.KeyUse != nil {
		perms.Activity = keyuse.Assess(rec, found, perms, s.opts.Now())
	}
	return nil, perms, nil
}
