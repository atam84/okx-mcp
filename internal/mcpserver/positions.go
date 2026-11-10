package mcpserver

import (
	"context"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

const positionsNotIncluded = "Trading bots, copy trading and sub-accounts are not read"

// MarginCurrency is one margin currency's cross-margin figures (Futures mode).
type MarginCurrency struct {
	Asset             string  `json:"asset"`
	Equity            string  `json:"equity,omitempty"`
	UnrealizedPnL     string  `json:"unrealized_pnl,omitempty"`
	InitialMargin     string  `json:"initial_margin,omitempty"`
	MaintenanceMargin string  `json:"maintenance_margin,omitempty"`
	MarginRatio       *string `json:"margin_ratio" jsonschema:"equity / maintenance margin for this currency's cross positions; liquidation starts at 1 or below"`
}

// AccountRisk is the trading account's margin summary. The account-level
// figures are in USD, as OKX reports them.
type AccountRisk struct {
	TotalEquityUSD       string           `json:"total_equity_usd,omitempty"`
	AdjustedEquityUSD    string           `json:"adjusted_equity_usd,omitempty" jsonschema:"equity after collateral haircuts, used for the margin ratio"`
	InitialMarginUSD     string           `json:"initial_margin_usd,omitempty"`
	MaintenanceMarginUSD string           `json:"maintenance_margin_usd,omitempty"`
	UnrealizedPnLUSD     string           `json:"unrealized_pnl_usd,omitempty"`
	NotionalUSD          string           `json:"notional_usd,omitempty" jsonschema:"gross value of open derivatives positions"`
	MarginRatio          *string          `json:"margin_ratio" jsonschema:"adjusted equity / maintenance margin (Spot, Multi-currency and Portfolio margin modes); OKX starts liquidating at 1 or below; null when OKX reports none"`
	Currencies           []MarginCurrency `json:"margin_currencies" jsonschema:"per-currency cross margin (Futures mode)"`
}

// PositionView is one open position.
type PositionView struct {
	Instrument             string  `json:"instrument"`
	InstrumentType         string  `json:"instrument_type" jsonschema:"SWAP, FUTURES, OPTION or MARGIN"`
	Direction              string  `json:"direction" jsonschema:"LONG or SHORT"`
	PositionSide           string  `json:"position_side" jsonschema:"net in net mode; long or short in long/short mode"`
	MarginMode             string  `json:"margin_mode" jsonschema:"cross or isolated"`
	Contracts              string  `json:"contracts,omitempty" jsonschema:"position size in contracts (derivatives), always positive"`
	Size                   string  `json:"size,omitempty" jsonschema:"position size in size_asset, always positive"`
	SizeAsset              string  `json:"size_asset,omitempty"`
	EntryPrice             string  `json:"entry_price"`
	BreakEvenPrice         string  `json:"break_even_price,omitempty"`
	MarkPrice              string  `json:"mark_price"`
	PriceMovePct           *string `json:"price_move_pct" jsonschema:"mark price versus entry price, in percent; positive means the price moved in the position's favour"`
	LiquidationPrice       *string `json:"liquidation_price" jsonschema:"OKX's estimate; null when there is none"`
	LiquidationDistancePct *string `json:"liquidation_distance_pct" jsonschema:"how far the mark price can move against the position before liquidation, in percent"`
	Leverage               string  `json:"leverage,omitempty"`
	MarginAsset            string  `json:"margin_asset,omitempty"`
	Margin                 string  `json:"margin,omitempty" jsonschema:"initial margin (cross) or margin (isolated), in USD for cross and in the margin asset for isolated, as OKX reports it"`
	MaintenanceMargin      string  `json:"maintenance_margin,omitempty"`
	NotionalUSD            string  `json:"notional_usd,omitempty"`
	UnrealizedPnL          string  `json:"unrealized_pnl,omitempty" jsonschema:"in the margin asset"`
	PnLPctOfMargin         *string `json:"pnl_pct_of_margin" jsonschema:"unrealized P&L / margin (ROE), in percent, as OKX computes it"`
	RealizedPnL            string  `json:"realized_pnl,omitempty" jsonschema:"since the position was opened, including fees and funding"`
	FundingFees            string  `json:"funding_fees,omitempty"`
	ADLRank                string  `json:"adl_rank,omitempty" jsonschema:"auto-deleveraging rank, 0 to 5; higher is closer to the front"`
	OpenedAt               string  `json:"opened_at,omitempty"`
}

// PositionsOverview is the trading account's margin, positions and their
// open orders.
type PositionsOverview struct {
	GeneratedAt   time.Time      `json:"generated_at"`
	AmountsHidden bool           `json:"amounts_hidden,omitempty" jsonschema:"true when quantities and values were removed by the server's privacy setting"`
	AccountMode   string         `json:"account_mode" jsonschema:"spot, futures, multi_currency_margin or portfolio_margin"`
	PositionMode  string         `json:"position_mode" jsonschema:"net or long_short"`
	Account       AccountRisk    `json:"account"`
	Positions     []PositionView `json:"positions"`
	OpenOrders    []OrderView    `json:"open_orders" jsonschema:"open derivatives and margin orders, including TP/SL, trigger and trailing stops"`
	Warnings      []string       `json:"warnings" jsonschema:"parts that could not be read; the rest of the result is still valid"`
	NotIncluded   string         `json:"not_included"`
}

func (p *PositionsOverview) HideAmounts() {
	p.AmountsHidden = true
	a := &p.Account
	a.TotalEquityUSD, a.AdjustedEquityUSD, a.InitialMarginUSD, a.MaintenanceMarginUSD, a.UnrealizedPnLUSD, a.NotionalUSD = "", "", "", "", "", ""
	for i := range a.Currencies {
		c := &a.Currencies[i]
		c.Equity, c.UnrealizedPnL, c.InitialMargin, c.MaintenanceMargin = "", "", "", ""
	}
	for i := range p.Positions {
		v := &p.Positions[i]
		v.Contracts, v.Size, v.Margin, v.MaintenanceMargin, v.NotionalUSD = "", "", "", "", ""
		v.UnrealizedPnL, v.RealizedPnL, v.FundingFees = "", "", ""
	}
	for i := range p.OpenOrders {
		p.OpenOrders[i].hideAmounts()
	}
}

func registerPositionsTool(server *mcp.Server, s *service, annotations func(string) *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_positions",
		Description: "Get the user's OKX derivatives and margin positions (perpetual swaps, expiry futures, options, margin): direction, " +
			"size, entry, mark, break-even and liquidation price, distance to liquidation, leverage, margin, unrealized and realized P&L, " +
			"plus the account's margin ratio and the open orders on these instruments, including stop-loss, take-profit and trailing orders.",
		Annotations: annotations("OKX positions"),
	}, s.getPositions)
}

var accountModes = map[string]string{okx.AcctSpot: "spot", okx.AcctFutures: "futures",
	okx.AcctMultiCurrency: "multi_currency_margin", okx.AcctPortfolio: "portfolio_margin"}

func positionMode(posMode string) string {
	if posMode == "long_short_mode" {
		return "long_short"
	}
	return "net"
}

func (s *service) getPositions(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, PositionsOverview, error) {
	var zero PositionsOverview
	cfg, err := s.requireKey(ctx)
	if err != nil {
		return nil, zero, err
	}
	positions, err := s.ex.Positions(ctx)
	if err != nil {
		return nil, zero, fmt.Errorf("positions: %w", err)
	}
	out := PositionsOverview{GeneratedAt: s.opts.Now().UTC(), AccountMode: accountModes[cfg.AcctLv], PositionMode: positionMode(cfg.PosMode),
		Positions: []PositionView{}, OpenOrders: []OrderView{}, Warnings: []string{}, NotIncluded: positionsNotIncluded}
	out.Account.Currencies = []MarginCurrency{}
	if balance, err := s.ex.Balance(ctx); err != nil {
		out.Warnings = append(out.Warnings, fmt.Sprintf("account margin could not be read: %v", err))
	} else {
		out.Account = accountRisk(balance)
	}

	instruments := map[string]map[string]okx.Instrument{}
	for _, p := range positions {
		t := p.InstType
		if _, done := instruments[t]; done || (t != okx.InstSwap && t != okx.InstFutures) {
			continue
		}
		byID, err := s.instrumentsOf(ctx, t)
		if err != nil {
			out.Warnings = append(out.Warnings, err.Error())
		}
		instruments[t] = byID
	}
	for _, p := range positions {
		if view, ok := positionView(p, instruments[p.InstType][p.InstID]); ok {
			out.Positions = append(out.Positions, view)
		}
	}
	sort.SliceStable(out.Positions, func(i, j int) bool { return out.Positions[i].Instrument < out.Positions[j].Instrument })

	if views, warnings, err := s.loadOpenOrders(ctx); err != nil {
		out.Warnings = append(out.Warnings, err.Error())
	} else {
		out.Warnings = append(out.Warnings, warnings...)
		for _, v := range views {
			if v.InstrumentType != okx.InstSpot {
				out.OpenOrders = append(out.OpenOrders, v)
			}
		}
		if _, err := s.addMarketContext(ctx, out.OpenOrders, &out.Warnings); err != nil {
			out.Warnings = append(out.Warnings, err.Error())
		}
	}
	if s.opts.HideAmounts {
		out.HideAmounts()
	}
	return nil, out, nil
}

func accountRisk(b okx.AccountBalance) AccountRisk {
	r := AccountRisk{TotalEquityUSD: nonZeroText(b.TotalEq), AdjustedEquityUSD: nonZeroText(b.AdjEq), InitialMarginUSD: nonZeroText(b.Imr),
		MaintenanceMarginUSD: nonZeroText(b.Mmr), UnrealizedPnLUSD: nonZeroText(b.Upl), NotionalUSD: nonZeroText(b.NotionalUsd),
		Currencies: []MarginCurrency{}}
	if ratio := positiveText(b.MgnRatio); ratio != "" {
		r.MarginRatio = &ratio
	}
	for _, d := range b.Details {
		if nonZeroText(d.Imr) == "" && nonZeroText(d.Mmr) == "" {
			continue
		}
		c := MarginCurrency{Asset: d.Ccy, Equity: nonZeroText(d.Eq), UnrealizedPnL: nonZeroText(d.Upl),
			InitialMargin: nonZeroText(d.Imr), MaintenanceMargin: nonZeroText(d.Mmr)}
		if ratio := positiveText(d.MgnRatio); ratio != "" {
			c.MarginRatio = &ratio
		}
		r.Currencies = append(r.Currencies, c)
	}
	return r
}

// positionView returns false for an empty position.
func positionView(p okx.Position, inst okx.Instrument) (PositionView, bool) {
	size := decimal(p.Pos)
	if size == nil || size.Sign() == 0 {
		return PositionView{}, false
	}
	long := size.Sign() > 0
	switch p.PosSide {
	case "long":
		long = true
	case "short":
		long = false
	}
	if p.InstType == okx.InstMargin {
		base, _ := baseQuote(p.InstID)
		long = p.PosCcy == base
	}
	size = new(big.Rat).Abs(size)
	v := PositionView{
		Instrument: p.InstID, InstrumentType: p.InstType, Direction: "SHORT", PositionSide: p.PosSide, MarginMode: p.MgnMode,
		EntryPrice: string(p.AvgPx), BreakEvenPrice: positiveText(p.BePx), MarkPrice: string(p.MarkPx),
		Leverage: positiveText(p.Lever), MarginAsset: p.Ccy, MaintenanceMargin: nonZeroText(p.Mmr), NotionalUSD: nonZeroText(p.NotionalUsd),
		UnrealizedPnL: string(p.Upl), RealizedPnL: nonZeroText(p.RealizedPnl), FundingFees: nonZeroText(p.FundingFee),
		ADLRank: string(p.Adl), OpenedAt: millisToRFC3339(p.CTime),
	}
	if long {
		v.Direction = "LONG"
	}
	switch p.InstType {
	case okx.InstMargin:
		v.Size, v.SizeAsset = portfolio.FormatDecimal(size, 16), p.PosCcy
	default:
		v.Contracts = portfolio.FormatDecimal(size, 16)
		if ctVal := decimal(inst.CtVal); ctVal != nil && inst.CtType == "linear" {
			v.Size, v.SizeAsset = portfolio.FormatDecimal(new(big.Rat).Mul(size, ctVal), 16), inst.CtValCcy
		}
	}
	v.Margin = nonZeroText(p.Imr)
	if strings.EqualFold(p.MgnMode, "isolated") {
		v.Margin = nonZeroText(p.Margin)
	}
	if ratio := decimal(p.UplRatio); ratio != nil {
		v.PnLPctOfMargin = scaled(ratio, big.NewRat(100, 1))
	}
	// favour flips the sign of a price move for shorts, so positive is always good.
	favour := big.NewRat(1, 1)
	if !long {
		favour = big.NewRat(-1, 1)
	}
	entry, mark := decimal(p.AvgPx), decimal(p.MarkPx)
	if entry != nil && mark != nil && entry.Sign() > 0 {
		v.PriceMovePct = scaled(pctChangeRat(mark, entry), favour)
	}
	if liq := decimal(p.LiqPx); liq != nil && liq.Sign() > 0 {
		v.LiquidationPrice = rate(liq)
		if mark != nil && mark.Sign() > 0 {
			// A long is liquidated below the mark price and a short above it, so
			// (mark - liq) / mark is the room left for a long, negated for a short.
			v.LiquidationDistancePct = scaled(pctChangeRat(liq, mark), new(big.Rat).Neg(favour))
		}
	}
	return v, true
}
