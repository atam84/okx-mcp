// Package mcpserver exposes the read-only Binance portfolio as MCP tools.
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

	"ro-binance-mcp/internal/binance"
	"ro-binance-mcp/internal/portfolio"
)

const (
	symbolsTTL     = time.Hour
	pricesTTL      = 15 * time.Second
	permissionsTTL = 10 * time.Minute
)

const instructions = `Read-only access to the user's own Binance account: the Spot and Funding wallets valued in USDT,
open Spot orders, USDⓈ-M Futures positions and open orders (including stop-loss and take-profit orders),
and the trade history of one Spot or USDⓈ-M Futures pair at a time.
The server verifies that the API key has no trading, transfer or withdrawal permission before reading any account data,
and it cannot place, change or cancel orders.
Values are estimates from last-traded prices, not executable quotes, and USDT is not USD.
get_portfolio: ` + portfolio.NotIncluded + `.
Holdings, orders, positions and trades are sensitive financial data: fetch them only when the user asks, and do not repeat them in full unless asked.`

// Exchange is the subset of the Binance client the tools use.
type Exchange interface {
	APIRestrictions(ctx context.Context) (binance.KeyPermissions, error)
	SpotAccount(ctx context.Context) (binance.Account, error)
	FundingAssets(ctx context.Context) ([]binance.Balance, error)
	SpotOpenOrders(ctx context.Context) ([]binance.SpotOrder, error)
	FuturesAccountInfo(ctx context.Context) (binance.FuturesAccount, error)
	FuturesPositions(ctx context.Context) ([]binance.FuturesPosition, error)
	FuturesOpenOrders(ctx context.Context) ([]binance.FuturesOrder, error)
	FuturesOpenAlgoOrders(ctx context.Context) ([]binance.FuturesAlgoOrder, error)
	SpotTrades(ctx context.Context, q binance.TradeQuery) ([]binance.SpotTrade, error)
	FuturesTrades(ctx context.Context, q binance.TradeQuery) ([]binance.FuturesTrade, error)
	Symbols(ctx context.Context) (binance.ExchangeInfo, error)
	Prices(ctx context.Context) ([]binance.Ticker, error)
}

type Options struct {
	Version string
	// HideAmounts removes quantities, values and totals from account tools.
	HideAmounts bool
	// CredentialsErr, when set, is why account tools are unavailable (for
	// example, setup has not been run). Price lookups still work.
	CredentialsErr error
	Now            func() time.Time
}

type service struct {
	ex   Exchange
	opts Options

	marketMu    sync.Mutex
	symbols     []binance.Symbol
	symbolsByID map[string]binance.Symbol
	symbolsAt   time.Time
	graph       portfolio.Graph
	lastPrices  map[string]*big.Rat
	pricesAt    time.Time

	permMu   sync.Mutex
	permOKAt time.Time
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

// New builds the MCP server. Every tool is read-only.
func New(ex Exchange, opts Options) *mcp.Server {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &service{ex: ex, opts: opts}
	server := mcp.NewServer(&mcp.Implementation{Name: "ro-binance", Title: "Binance (read-only)", Version: opts.Version},
		&mcp.ServerOptions{Instructions: instructions})
	closedWorld := false
	annotations := func(title string) *mcp.ToolAnnotations {
		return &mcp.ToolAnnotations{Title: title, ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: &closedWorld}
	}

	mcp.AddTool(server, &mcp.Tool{
		Name: "get_portfolio",
		Description: "Get the user's Binance holdings across the Spot and Funding wallets, one row per asset, " +
			"with quantity per wallet, USDT price, USDT value and share of the total, sorted by value. " +
			"Assets with no USDT price route are listed in unpriced_assets and excluded from the total. " +
			"Use this for questions about the overall portfolio, allocation or total value.",
		Annotations: annotations("Binance portfolio"),
	}, s.getPortfolio)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_spot_balances",
		Description: "Get the user's Binance Spot wallet balances, split into free and locked (in open orders), valued in USDT.",
		Annotations: annotations("Binance Spot balances"),
	}, s.getSpotBalances)
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_funding_balances",
		Description: "Get the user's Binance Funding wallet balances (the wallet used for P2P, Binance Pay and Gift Cards), " +
			"split into free, locked, freeze and withdrawing, valued in USDT.",
		Annotations: annotations("Binance Funding balances"),
	}, s.getFundingBalances)
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_asset_price",
		Description: "Get the current Binance last-traded price of one asset in USDT, routed through at most three Spot markets. " +
			"Public market data: does not read the user's account.",
		Annotations: annotations("Binance asset price"),
	}, s.getAssetPrice)
	mcp.AddTool(server, &mcp.Tool{
		Name: "check_key_permissions",
		Description: "Check what the configured Binance API key is allowed to do. Account tools refuse to run unless the key " +
			"is read-only. Use this when an account tool reports a permission or configuration problem.",
		Annotations: annotations("Binance API key permissions"),
	}, s.checkKeyPermissions)
	registerTradingTools(server, s, annotations)
	registerTradeHistoryTool(server, s, annotations)
	return server
}

// requireReadOnlyKey is the gate in front of every account read. A passing
// check is cached briefly; a failing one is re-checked on every call so a
// key fixed on Binance starts working without a restart.
func (s *service) requireReadOnlyKey(ctx context.Context) error {
	if s.opts.CredentialsErr != nil {
		return s.opts.CredentialsErr
	}
	s.permMu.Lock()
	defer s.permMu.Unlock()
	if !s.permOKAt.IsZero() && s.opts.Now().Sub(s.permOKAt) < permissionsTTL {
		return nil
	}
	perms, err := s.ex.APIRestrictions(ctx)
	if err != nil {
		return fmt.Errorf("could not verify that the API key is read-only, so no account data was read: %w", err)
	}
	return s.recordPermissions(perms)
}

// recordPermissions must be called with permMu held.
func (s *service) recordPermissions(perms binance.KeyPermissions) error {
	if !perms.ReadOnly {
		s.permOKAt = time.Time{}
		return fmt.Errorf("refusing to read account data: %s", perms.Summary)
	}
	s.permOKAt = s.opts.Now()
	return nil
}

// marketData is a cached view of Spot market data. Its maps are replaced, never
// modified, on refresh, so callers may read them without holding marketMu.
type marketData struct {
	graph   portfolio.Graph
	symbols map[string]binance.Symbol // trading pairs by symbol, e.g. "BTCUSDT"
	prices  map[string]*big.Rat       // last traded price by symbol
}

func (s *service) market(ctx context.Context) (marketData, error) {
	s.marketMu.Lock()
	defer s.marketMu.Unlock()
	now := s.opts.Now()
	symbolsStale := s.symbols == nil || now.Sub(s.symbolsAt) >= symbolsTTL
	if symbolsStale {
		info, err := s.ex.Symbols(ctx)
		if err != nil {
			return marketData{}, fmt.Errorf("trading pairs: %w", err)
		}
		byID := make(map[string]binance.Symbol, len(info.Symbols))
		for _, sym := range info.Symbols {
			byID[sym.Symbol] = sym
		}
		s.symbols, s.symbolsByID, s.symbolsAt = info.Symbols, byID, now
	}
	if symbolsStale || s.graph == nil || now.Sub(s.pricesAt) >= pricesTTL {
		tickers, err := s.ex.Prices(ctx)
		if err != nil {
			return marketData{}, fmt.Errorf("prices: %w", err)
		}
		prices := make(map[string]*big.Rat, len(tickers))
		for _, t := range tickers {
			if p, ok := new(big.Rat).SetString(strings.TrimSpace(t.Price)); ok && p.Sign() > 0 {
				prices[t.Symbol] = p
			}
		}
		s.graph, s.lastPrices, s.pricesAt = portfolio.MakeGraph(s.symbols, tickers), prices, now
	}
	return marketData{graph: s.graph, symbols: s.symbolsByID, prices: s.lastPrices}, nil
}

func (s *service) priceGraph(ctx context.Context) (portfolio.Graph, error) {
	m, err := s.market(ctx)
	return m.graph, err
}

func (s *service) getPortfolio(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, portfolio.Portfolio, error) {
	var zero portfolio.Portfolio
	if err := s.requireReadOnlyKey(ctx); err != nil {
		return nil, zero, err
	}
	account, err := s.ex.SpotAccount(ctx)
	if err != nil {
		return nil, zero, fmt.Errorf("spot balances: %w", err)
	}
	funding, err := s.ex.FundingAssets(ctx)
	if err != nil {
		return nil, zero, fmt.Errorf("funding balances: %w", err)
	}
	graph, err := s.priceGraph(ctx)
	if err != nil {
		return nil, zero, err
	}
	p, err := portfolio.BuildPortfolio([]portfolio.Wallet{
		{Name: "spot", Balances: account.Balances},
		{Name: "funding", Balances: funding},
	}, graph, s.opts.Now())
	if err != nil {
		return nil, zero, err
	}
	if s.opts.HideAmounts {
		p.HideAmounts()
	}
	return nil, p, nil
}

func (s *service) walletSnapshot(ctx context.Context, scope string, fetch func(context.Context) ([]binance.Balance, error)) (*mcp.CallToolResult, portfolio.Snapshot, error) {
	var zero portfolio.Snapshot
	if err := s.requireReadOnlyKey(ctx); err != nil {
		return nil, zero, err
	}
	balances, err := fetch(ctx)
	if err != nil {
		return nil, zero, fmt.Errorf("%s balances: %w", scope, err)
	}
	graph, err := s.priceGraph(ctx)
	if err != nil {
		return nil, zero, err
	}
	snap, err := portfolio.Build(scope, balances, graph, s.opts.Now())
	if err != nil {
		return nil, zero, err
	}
	if s.opts.HideAmounts {
		snap.HideAmounts()
	}
	return nil, snap, nil
}

func (s *service) getSpotBalances(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, portfolio.Snapshot, error) {
	return s.walletSnapshot(ctx, "spot", func(ctx context.Context) ([]binance.Balance, error) {
		account, err := s.ex.SpotAccount(ctx)
		return account.Balances, err
	})
}

func (s *service) getFundingBalances(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, portfolio.Snapshot, error) {
	return s.walletSnapshot(ctx, "funding", s.ex.FundingAssets)
}

var assetPattern = regexp.MustCompile(`^[\p{L}\p{N}]{1,20}$`)

func (s *service) getAssetPrice(ctx context.Context, _ *mcp.CallToolRequest, in priceInput) (*mcp.CallToolResult, PriceQuote, error) {
	asset := strings.ToUpper(strings.TrimSpace(in.Asset))
	if !assetPattern.MatchString(asset) {
		return nil, PriceQuote{}, fmt.Errorf("asset must be a Binance asset symbol such as BTC (letters and digits only)")
	}
	graph, err := s.priceGraph(ctx)
	if err != nil {
		return nil, PriceQuote{}, err
	}
	rate, path, ok := graph.QuoteRate(asset)
	if !ok {
		return nil, PriceQuote{}, fmt.Errorf("no USDT price for %s: it is not listed, not trading, or needs more than three Spot markets to reach USDT", asset)
	}
	return nil, PriceQuote{
		Asset: asset, PriceUSDT: portfolio.FormatRate(rate), ConversionPath: path,
		PriceSource: "Binance Spot last-traded ticker price", GeneratedAt: s.opts.Now().UTC(),
	}, nil
}

func (s *service) checkKeyPermissions(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, binance.KeyPermissions, error) {
	if s.opts.CredentialsErr != nil {
		return nil, binance.KeyPermissions{}, s.opts.CredentialsErr
	}
	perms, err := s.ex.APIRestrictions(ctx)
	if err != nil {
		return nil, binance.KeyPermissions{}, err
	}
	s.permMu.Lock()
	_ = s.recordPermissions(perms)
	s.permMu.Unlock()
	return nil, perms, nil
}
