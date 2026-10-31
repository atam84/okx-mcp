package mcpserver

import (
	"context"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"ro-binance-mcp/internal/binance"
	"ro-binance-mcp/internal/portfolio"
)

const futuresNotIncluded = "COIN-M Futures, Margin, Options, Portfolio Margin accounts, Trading Bots, Copy Trading and sub-accounts are not read; " +
	"Futures balances are not part of get_portfolio's total"

// SpotOpenOrder is one open Spot order, with the pair's market price for context.
type SpotOpenOrder struct {
	Symbol             string  `json:"symbol"`
	BaseAsset          string  `json:"base_asset,omitempty"`
	QuoteAsset         string  `json:"quote_asset,omitempty"`
	Side               string  `json:"side"`
	Type               string  `json:"type"`
	Status             string  `json:"status"`
	TimeInForce        string  `json:"time_in_force,omitempty"`
	Price              string  `json:"price,omitempty" jsonschema:"limit price in the quote asset; empty when the order has none"`
	StopPrice          string  `json:"stop_price,omitempty" jsonschema:"trigger price of a stop-loss or take-profit order, in the quote asset"`
	Quantity           string  `json:"quantity,omitempty" jsonschema:"ordered quantity of the base asset"`
	Filled             string  `json:"filled,omitempty" jsonschema:"quantity of the base asset already filled"`
	FilledPct          *string `json:"filled_pct"`
	RemainingValueUSDT *string `json:"remaining_value_usdt" jsonschema:"USDT value of the unfilled quantity at the order's trigger or limit price"`
	MarketPrice        *string `json:"market_price" jsonschema:"last traded price of the pair, in the quote asset"`
	DistancePct        *string `json:"distance_from_market_pct" jsonschema:"distance of the trigger price (stop orders) or limit price from the market price, in percent; negative means below the market"`
	OrderListID        string  `json:"order_list_id,omitempty" jsonschema:"set when the order is one leg of an OCO or other order list"`
	CreatedAt          string  `json:"created_at,omitempty"`
}

// SpotOpenOrders is every open Spot order.
type SpotOpenOrders struct {
	GeneratedAt        time.Time       `json:"generated_at"`
	PriceSource        string          `json:"price_source"`
	AmountsHidden      bool            `json:"amounts_hidden,omitempty" jsonschema:"true when quantities and values were removed by the server's privacy setting"`
	Count              int             `json:"count"`
	TotalRemainingUSDT string          `json:"total_remaining_usdt,omitempty" jsonschema:"USDT value of the unfilled part of all valued orders"`
	Orders             []SpotOpenOrder `json:"orders"`
}

func (o *SpotOpenOrders) HideAmounts() {
	o.AmountsHidden = true
	o.TotalRemainingUSDT = ""
	for i := range o.Orders {
		o.Orders[i].Quantity, o.Orders[i].Filled, o.Orders[i].RemainingValueUSDT = "", "", nil
	}
}

type FuturesAssetBalance struct {
	Asset            string `json:"asset"`
	WalletBalance    string `json:"wallet_balance,omitempty"`
	UnrealizedPnL    string `json:"unrealized_pnl,omitempty"`
	MarginBalance    string `json:"margin_balance,omitempty"`
	AvailableBalance string `json:"available_balance,omitempty"`
}

// FuturesAccountSummary totals are in USDT in single-asset mode and USD in
// multi-asset mode, as Binance reports them.
type FuturesAccountSummary struct {
	WalletBalance         string                `json:"wallet_balance,omitempty"`
	UnrealizedPnL         string                `json:"unrealized_pnl,omitempty"`
	MarginBalance         string                `json:"margin_balance,omitempty" jsonschema:"wallet balance plus unrealized P&L"`
	AvailableBalance      string                `json:"available_balance,omitempty"`
	PositionInitialMargin string                `json:"position_initial_margin,omitempty"`
	OpenOrderMargin       string                `json:"open_order_initial_margin,omitempty"`
	MaintenanceMargin     string                `json:"maintenance_margin,omitempty"`
	MarginRatioPct        *string               `json:"margin_ratio_pct" jsonschema:"maintenance margin / margin balance, in percent; cross-margin positions are liquidated at 100"`
	Assets                []FuturesAssetBalance `json:"assets"`
}

// FuturesPositionView is one open USDⓈ-M position.
type FuturesPositionView struct {
	Symbol                 string  `json:"symbol"`
	Direction              string  `json:"direction" jsonschema:"LONG or SHORT"`
	PositionSide           string  `json:"position_side" jsonschema:"BOTH in one-way mode; LONG or SHORT in hedge mode"`
	MarginMode             string  `json:"margin_mode" jsonschema:"cross or isolated"`
	Size                   string  `json:"size,omitempty" jsonschema:"position size in the base asset, always positive"`
	EntryPrice             string  `json:"entry_price"`
	BreakEvenPrice         string  `json:"break_even_price,omitempty"`
	MarkPrice              string  `json:"mark_price"`
	PriceMovePct           *string `json:"price_move_pct" jsonschema:"mark price versus entry price, in percent; positive means the price moved in the position's favour"`
	LiquidationPrice       *string `json:"liquidation_price" jsonschema:"null when Binance reports no liquidation price"`
	LiquidationDistancePct *string `json:"liquidation_distance_pct" jsonschema:"how far the mark price can move against the position before liquidation, in percent"`
	Notional               string  `json:"notional,omitempty" jsonschema:"position value at the mark price, in the margin asset"`
	MarginAsset            string  `json:"margin_asset,omitempty"`
	InitialMargin          string  `json:"initial_margin,omitempty"`
	EffectiveLeverage      *string `json:"effective_leverage" jsonschema:"notional / initial margin"`
	UnrealizedPnL          string  `json:"unrealized_pnl,omitempty"`
	PnLPctOfMargin         *string `json:"pnl_pct_of_margin" jsonschema:"unrealized P&L / initial margin (ROE), in percent"`
	ADLRank                string  `json:"adl_rank,omitempty" jsonschema:"auto-deleveraging queue rank, 0 to 4; higher is closer to the front"`
}

// FuturesOrderView is one open USDⓈ-M order: a regular order, or a
// conditional (stop-loss, take-profit, trailing) order from the Algo service.
type FuturesOrderView struct {
	Source          string  `json:"source" jsonschema:"order for regular orders; conditional for stop-loss, take-profit and trailing orders"`
	Symbol          string  `json:"symbol"`
	Side            string  `json:"side"`
	PositionSide    string  `json:"position_side,omitempty"`
	Type            string  `json:"type"`
	Status          string  `json:"status"`
	Price           string  `json:"price,omitempty" jsonschema:"limit price; empty for market-type orders"`
	TriggerPrice    string  `json:"trigger_price,omitempty"`
	ActivatePrice   string  `json:"activate_price,omitempty" jsonschema:"activation price of a trailing stop"`
	CallbackRatePct string  `json:"callback_rate_pct,omitempty" jsonschema:"trailing stop callback rate, in percent"`
	Quantity        string  `json:"quantity,omitempty"`
	Filled          string  `json:"filled,omitempty"`
	ReduceOnly      bool    `json:"reduce_only"`
	ClosePosition   bool    `json:"close_position" jsonschema:"true when the order closes the whole position when triggered"`
	WorkingType     string  `json:"working_type,omitempty" jsonschema:"price that triggers the order: MARK_PRICE or CONTRACT_PRICE"`
	MarkPrice       *string `json:"mark_price"`
	DistancePct     *string `json:"distance_from_mark_pct" jsonschema:"distance of the trigger price (or limit price) from the mark price, in percent; negative means below"`
	CreatedAt       string  `json:"created_at,omitempty"`
}

// FuturesOverview is the USDⓈ-M Futures account, positions and open orders.
type FuturesOverview struct {
	GeneratedAt   time.Time             `json:"generated_at"`
	AmountsHidden bool                  `json:"amounts_hidden,omitempty" jsonschema:"true when quantities and values were removed by the server's privacy setting"`
	Account       FuturesAccountSummary `json:"account"`
	Positions     []FuturesPositionView `json:"positions"`
	OpenOrders    []FuturesOrderView    `json:"open_orders"`
	Warnings      []string              `json:"warnings" jsonschema:"parts that could not be read; the rest of the result is still valid"`
	NotIncluded   string                `json:"not_included"`
}

func (f *FuturesOverview) HideAmounts() {
	f.AmountsHidden = true
	a := &f.Account
	a.WalletBalance, a.UnrealizedPnL, a.MarginBalance, a.AvailableBalance = "", "", "", ""
	a.PositionInitialMargin, a.OpenOrderMargin, a.MaintenanceMargin = "", "", ""
	for i := range a.Assets {
		b := &a.Assets[i]
		b.WalletBalance, b.UnrealizedPnL, b.MarginBalance, b.AvailableBalance = "", "", "", ""
	}
	for i := range f.Positions {
		p := &f.Positions[i]
		p.Size, p.Notional, p.InitialMargin, p.UnrealizedPnL = "", "", "", ""
	}
	for i := range f.OpenOrders {
		f.OpenOrders[i].Quantity, f.OpenOrders[i].Filled = "", ""
	}
}

func registerTradingTools(server *mcp.Server, s *service, annotations func(string) *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_open_orders",
		Description: "Get the user's open Binance Spot orders across all pairs: side, type, limit and stop price, quantity, " +
			"how much is filled, the USDT value still unfilled, and the pair's current price with the distance to it. " +
			"Read-only: this lists orders, it cannot place or cancel them.",
		Annotations: annotations("Binance Spot open orders"),
	}, s.getOpenOrders)
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_futures_positions",
		Description: "Get the user's Binance USDⓈ-M Futures account: wallet and margin balance, margin ratio, open positions " +
			"(direction, size, entry, mark and liquidation price, effective leverage, unrealized P&L) and open orders, " +
			"including stop-loss, take-profit and trailing orders. COIN-M Futures are not read. " +
			"Read-only: it cannot open, close or change positions or orders.",
		Annotations: annotations("Binance Futures positions"),
	}, s.getFuturesPositions)
}

func (s *service) getOpenOrders(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, SpotOpenOrders, error) {
	var zero SpotOpenOrders
	if err := s.requireReadOnlyKey(ctx); err != nil {
		return nil, zero, err
	}
	orders, err := s.ex.SpotOpenOrders(ctx)
	if err != nil {
		return nil, zero, fmt.Errorf("spot open orders: %w", err)
	}
	market, err := s.market(ctx)
	if err != nil {
		return nil, zero, err
	}
	out := SpotOpenOrders{GeneratedAt: s.opts.Now().UTC(), PriceSource: "Binance Spot last-traded ticker price",
		Count: len(orders), Orders: []SpotOpenOrder{}}
	total := new(big.Rat)
	for _, o := range orders {
		view := SpotOpenOrder{
			Symbol: o.Symbol, Side: o.Side, Type: o.Type, Status: o.Status, TimeInForce: o.TimeInForce,
			Price: positiveText(o.Price), StopPrice: positiveText(o.StopPrice),
			Quantity: string(o.OrigQty), Filled: string(o.ExecutedQty), CreatedAt: millisToRFC3339(o.Time),
		}
		if id := strings.TrimSpace(string(o.OrderListID)); id != "" && id != "-1" {
			view.OrderListID = id
		}
		qty, filled := decimal(o.OrigQty), decimal(o.ExecutedQty)
		if qty != nil && filled != nil && qty.Sign() > 0 {
			view.FilledPct = pct(filled, qty)
		}
		reference := firstPositive(decimal(o.StopPrice), decimal(o.Price))
		marketPrice := market.prices[o.Symbol]
		if marketPrice != nil {
			view.MarketPrice = rate(marketPrice)
			if reference != nil {
				view.DistancePct = pctChange(reference, marketPrice)
			}
		}
		if sym, ok := market.symbols[o.Symbol]; ok {
			view.BaseAsset, view.QuoteAsset = sym.BaseAsset, sym.QuoteAsset
			if reference == nil {
				reference = marketPrice
			}
			quoteRate, _, priced := market.graph.QuoteRate(sym.QuoteAsset)
			if priced && reference != nil && qty != nil && filled != nil {
				remaining := new(big.Rat).Sub(qty, filled)
				value := new(big.Rat).Mul(new(big.Rat).Mul(remaining, reference), quoteRate)
				view.RemainingValueUSDT = amount(value)
				total.Add(total, value)
			}
		}
		out.Orders = append(out.Orders, view)
	}
	sort.SliceStable(out.Orders, func(i, j int) bool { return out.Orders[i].CreatedAt > out.Orders[j].CreatedAt })
	out.TotalRemainingUSDT = portfolio.FormatDecimal(total, 8)
	if s.opts.HideAmounts {
		out.HideAmounts()
	}
	return nil, out, nil
}

func (s *service) getFuturesPositions(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, FuturesOverview, error) {
	var zero FuturesOverview
	if err := s.requireReadOnlyKey(ctx); err != nil {
		return nil, zero, err
	}
	account, err := s.ex.FuturesAccountInfo(ctx)
	if err != nil {
		return nil, zero, fmt.Errorf("futures account: %w", err)
	}
	positions, err := s.ex.FuturesPositions(ctx)
	if err != nil {
		return nil, zero, fmt.Errorf("futures positions: %w", err)
	}
	out := FuturesOverview{GeneratedAt: s.opts.Now().UTC(), Account: futuresAccountSummary(account),
		Positions: []FuturesPositionView{}, OpenOrders: []FuturesOrderView{}, Warnings: []string{}, NotIncluded: futuresNotIncluded}

	// positionRisk also lists symbols that only have open orders; their mark
	// price gives those orders a reference too.
	markPrices := map[string]*big.Rat{}
	for _, p := range positions {
		if mark := decimal(p.MarkPrice); mark != nil && mark.Sign() > 0 {
			markPrices[p.Symbol] = mark
		}
		if view, ok := futuresPositionView(p); ok {
			out.Positions = append(out.Positions, view)
		}
	}
	sort.SliceStable(out.Positions, func(i, j int) bool { return out.Positions[i].Symbol < out.Positions[j].Symbol })

	if orders, err := s.ex.FuturesOpenOrders(ctx); err != nil {
		out.Warnings = append(out.Warnings, fmt.Sprintf("regular open orders could not be read: %v", err))
	} else {
		for _, o := range orders {
			out.OpenOrders = append(out.OpenOrders, FuturesOrderView{
				Source: "order", Symbol: o.Symbol, Side: o.Side, PositionSide: o.PositionSide,
				Type: firstNonEmpty(o.OrigType, o.Type), Status: o.Status,
				Price: positiveText(o.Price), TriggerPrice: positiveText(o.StopPrice),
				ActivatePrice: positiveText(o.ActivatePrice), CallbackRatePct: positiveText(o.PriceRate),
				Quantity: string(o.OrigQty), Filled: string(o.ExecutedQty),
				ReduceOnly: isTrue(o.ReduceOnly), ClosePosition: isTrue(o.ClosePosition), WorkingType: o.WorkingType,
				CreatedAt: millisToRFC3339(o.Time),
			})
		}
	}
	if algo, err := s.ex.FuturesOpenAlgoOrders(ctx); err != nil {
		out.Warnings = append(out.Warnings, fmt.Sprintf("stop-loss / take-profit (conditional) orders could not be read: %v", err))
	} else {
		for _, o := range algo {
			out.OpenOrders = append(out.OpenOrders, FuturesOrderView{
				Source: "conditional", Symbol: o.Symbol, Side: o.Side, PositionSide: o.PositionSide,
				Type: firstNonEmpty(o.OrderType, o.AlgoType), Status: o.AlgoStatus,
				Price: positiveText(o.Price), TriggerPrice: positiveText(o.TriggerPrice),
				ActivatePrice: positiveText(o.ActivatePrice), CallbackRatePct: positiveText(o.CallbackRate),
				Quantity:   positiveText(o.Quantity),
				ReduceOnly: isTrue(o.ReduceOnly), ClosePosition: isTrue(o.ClosePosition), WorkingType: o.WorkingType,
				CreatedAt: millisToRFC3339(o.CreateTime),
			})
		}
	}
	for i := range out.OpenOrders {
		o := &out.OpenOrders[i]
		mark := markPrices[o.Symbol]
		if mark == nil {
			continue
		}
		o.MarkPrice = rate(mark)
		if ref := firstPositive(decimal(binance.Text(o.TriggerPrice)), decimal(binance.Text(o.Price))); ref != nil {
			o.DistancePct = pctChange(ref, mark)
		}
	}
	sort.SliceStable(out.OpenOrders, func(i, j int) bool {
		if out.OpenOrders[i].Symbol != out.OpenOrders[j].Symbol {
			return out.OpenOrders[i].Symbol < out.OpenOrders[j].Symbol
		}
		return out.OpenOrders[i].CreatedAt < out.OpenOrders[j].CreatedAt
	})
	if s.opts.HideAmounts {
		out.HideAmounts()
	}
	return nil, out, nil
}

func futuresAccountSummary(a binance.FuturesAccount) FuturesAccountSummary {
	sum := FuturesAccountSummary{
		WalletBalance: string(a.TotalWalletBalance), UnrealizedPnL: string(a.TotalUnrealizedProfit),
		MarginBalance: string(a.TotalMarginBalance), AvailableBalance: string(a.AvailableBalance),
		PositionInitialMargin: string(a.TotalPositionInitialMargin), OpenOrderMargin: string(a.TotalOpenOrderInitialMargin),
		MaintenanceMargin: string(a.TotalMaintMargin), Assets: []FuturesAssetBalance{},
	}
	if maint, balance := decimal(a.TotalMaintMargin), decimal(a.TotalMarginBalance); maint != nil && balance != nil && balance.Sign() > 0 {
		sum.MarginRatioPct = pct(maint, balance)
	}
	for _, asset := range a.Assets {
		wallet, margin := decimal(asset.WalletBalance), decimal(asset.MarginBalance)
		if (wallet == nil || wallet.Sign() == 0) && (margin == nil || margin.Sign() == 0) {
			continue
		}
		sum.Assets = append(sum.Assets, FuturesAssetBalance{Asset: asset.Asset, WalletBalance: string(asset.WalletBalance),
			UnrealizedPnL: string(asset.UnrealizedProfit), MarginBalance: string(asset.MarginBalance),
			AvailableBalance: string(asset.AvailableBalance)})
	}
	return sum
}

// futuresPositionView returns false for symbols that have open orders but no position.
func futuresPositionView(p binance.FuturesPosition) (FuturesPositionView, bool) {
	amt := decimal(p.PositionAmt)
	if amt == nil || amt.Sign() == 0 {
		return FuturesPositionView{}, false
	}
	long := amt.Sign() > 0
	if p.PositionSide == "SHORT" {
		long = false
	} else if p.PositionSide == "LONG" {
		long = true
	}
	v := FuturesPositionView{
		Symbol: p.Symbol, Direction: "SHORT", PositionSide: p.PositionSide, MarginMode: "cross",
		Size: portfolio.FormatDecimal(new(big.Rat).Abs(amt), 16), EntryPrice: string(p.EntryPrice),
		BreakEvenPrice: positiveText(p.BreakEvenPrice), MarkPrice: string(p.MarkPrice),
		MarginAsset: p.MarginAsset, InitialMargin: string(p.PositionInitialMargin),
		UnrealizedPnL: string(p.UnrealizedProfit), ADLRank: string(p.ADL),
	}
	if long {
		v.Direction = "LONG"
	}
	if w := decimal(p.IsolatedWallet); w != nil && w.Sign() > 0 {
		v.MarginMode = "isolated"
	}
	// favour flips the sign of a price move for shorts, so positive is always good.
	favour := big.NewRat(1, 1)
	if !long {
		favour = big.NewRat(-1, 1)
	}
	entry, mark := decimal(p.EntryPrice), decimal(p.MarkPrice)
	if entry != nil && mark != nil && entry.Sign() > 0 {
		v.PriceMovePct = scaled(pctChangeRat(mark, entry), favour)
	}
	if liq := decimal(p.LiquidationPrice); liq != nil && liq.Sign() > 0 {
		v.LiquidationPrice = rate(liq)
		if mark != nil && mark.Sign() > 0 {
			// A long is liquidated below the mark price and a short above it, so
			// (mark - liq) / mark is the room left for a long, negated for a short.
			v.LiquidationDistancePct = scaled(pctChangeRat(liq, mark), new(big.Rat).Neg(favour))
		}
	}
	notional := decimal(p.Notional)
	if notional != nil {
		notional.Abs(notional)
		v.Notional = portfolio.FormatDecimal(notional, 8)
	}
	margin := decimal(p.PositionInitialMargin)
	if margin != nil && margin.Sign() > 0 {
		if notional != nil {
			v.EffectiveLeverage = fixed(new(big.Rat).Quo(notional, margin), 2)
		}
		if pnl := decimal(p.UnrealizedProfit); pnl != nil {
			v.PnLPctOfMargin = pct(pnl, margin)
		}
	}
	return v, true
}

// decimal parses a signed decimal; it returns nil for empty or invalid text.
func decimal(t binance.Text) *big.Rat {
	s := strings.TrimSpace(string(t))
	if s == "" {
		return nil
	}
	n, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil
	}
	return n
}

// positiveText keeps a value only when it is a number above zero: Binance
// sends "0" or "0.00000000" for prices an order does not have.
func positiveText(t binance.Text) string {
	if n := decimal(t); n != nil && n.Sign() > 0 {
		return strings.TrimSpace(string(t))
	}
	return ""
}

func firstPositive(values ...*big.Rat) *big.Rat {
	for _, v := range values {
		if v != nil && v.Sign() > 0 {
			return v
		}
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func isTrue(t binance.Text) bool { return strings.EqualFold(strings.TrimSpace(string(t)), "true") }

// pctChangeRat is (value - base) / base * 100.
func pctChangeRat(value, base *big.Rat) *big.Rat {
	diff := new(big.Rat).Sub(value, base)
	return diff.Quo(diff.Mul(diff, big.NewRat(100, 1)), base)
}

func pctChange(value, base *big.Rat) *string { return fixed(pctChangeRat(value, base), 2) }

func pct(part, whole *big.Rat) *string {
	p := new(big.Rat).Quo(new(big.Rat).Mul(part, big.NewRat(100, 1)), whole)
	return fixed(p, 2)
}

func scaled(n, factor *big.Rat) *string { return fixed(new(big.Rat).Mul(n, factor), 2) }

func fixed(n *big.Rat, places int) *string {
	s := portfolio.FormatDecimal(n, places)
	return &s
}

func rate(n *big.Rat) *string {
	s := portfolio.FormatRate(n)
	return &s
}

func amount(n *big.Rat) *string { return fixed(n, 8) }

func millisToRFC3339(t binance.Text) string {
	ms, err := strconv.ParseInt(strings.TrimSpace(string(t)), 10, 64)
	if err != nil || ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}
