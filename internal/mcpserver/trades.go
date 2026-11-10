package mcpserver

import (
	"context"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

const (
	// OKX's fills-history covers the last 3 months.
	tradeRetentionMonths = 3
	// maxFillPages caps one call at 1000 trades (10 requests).
	maxFillPages      = 10
	defaultTradeLimit = 100
	maxTradeLimit     = 500
)

var instrumentPattern = regexp.MustCompile(`^[A-Z0-9]{1,20}(-[A-Z0-9_]{1,20}){1,4}$`)

var markets = map[string]string{"spot": okx.InstSpot, "margin": okx.InstMargin, "swap": okx.InstSwap,
	"futures": okx.InstFutures, "option": okx.InstOption}

type tradeHistoryInput struct {
	Instrument string `json:"instrument,omitempty" jsonschema:"OKX instrument ID such as BTC-USDT (Spot) or BTC-USDT-SWAP (perpetual); omit for every instrument of the market"`
	Market     string `json:"market,omitempty" jsonschema:"spot, swap, futures, margin or option; inferred from instrument when omitted, otherwise spot"`
	StartDate  string `json:"start_date,omitempty" jsonschema:"start of the period as YYYY-MM-DD (UTC) or an RFC 3339 time, at most 3 months ago; omit for the most recent trades"`
	EndDate    string `json:"end_date,omitempty" jsonschema:"end of the period as YYYY-MM-DD (inclusive, UTC) or an RFC 3339 time; defaults to now; needs start_date"`
	Limit      int    `json:"limit,omitempty" jsonschema:"maximum number of trades to list, newest first; default 100, at most 500; the summaries cover every trade found"`
}

// Trade is one filled trade.
type Trade struct {
	Time          string `json:"time"`
	Instrument    string `json:"instrument"`
	Side          string `json:"side" jsonschema:"buy or sell"`
	PositionSide  string `json:"position_side,omitempty" jsonschema:"derivatives: net, long or short"`
	Price         string `json:"price" jsonschema:"in the quote or settlement asset"`
	Quantity      string `json:"quantity,omitempty" jsonschema:"in the base asset"`
	Contracts     string `json:"contracts,omitempty" jsonschema:"derivatives: the number of contracts"`
	QuoteQuantity string `json:"quote_quantity,omitempty" jsonschema:"price times quantity, in the quote or settlement asset"`
	Fee           string `json:"fee,omitempty" jsonschema:"fee paid (positive) or rebate received (negative)"`
	FeeAsset      string `json:"fee_asset,omitempty"`
	RealizedPnL   string `json:"realized_pnl,omitempty" jsonschema:"derivatives: P&L of a closing fill, excluding fees, as OKX reports it"`
	Maker         bool   `json:"maker" jsonschema:"true when the trade filled one of the user's resting orders"`
	OrderID       string `json:"order_id"`
	TradeID       string `json:"trade_id"`
}

type AssetAmount struct {
	Asset  string `json:"asset"`
	Amount string `json:"amount,omitempty"`
}

// TradeSummary covers every trade found of one instrument, not only the listed ones.
type TradeSummary struct {
	Instrument     string        `json:"instrument"`
	BaseAsset      string        `json:"base_asset,omitempty"`
	QuoteAsset     string        `json:"quote_asset,omitempty"`
	Trades         int           `json:"trades"`
	Buys           int           `json:"buys"`
	Sells          int           `json:"sells"`
	BoughtQuantity string        `json:"bought_quantity,omitempty" jsonschema:"base asset bought"`
	SoldQuantity   string        `json:"sold_quantity,omitempty" jsonschema:"base asset sold"`
	SpentQuote     string        `json:"spent_quote,omitempty" jsonschema:"quote asset paid for buys"`
	ReceivedQuote  string        `json:"received_quote,omitempty" jsonschema:"quote asset received for sells"`
	AvgBuyPrice    *string       `json:"avg_buy_price" jsonschema:"volume-weighted average buy price"`
	AvgSellPrice   *string       `json:"avg_sell_price" jsonschema:"volume-weighted average sell price"`
	Fees           []AssetAmount `json:"fees" jsonschema:"total fees paid (rebates subtracted), per asset"`
	RealizedPnL    []AssetAmount `json:"realized_pnl,omitempty" jsonschema:"derivatives: total realized P&L per asset, excluding fees"`
	FirstTradeAt   string        `json:"first_trade_at,omitempty"`
	LastTradeAt    string        `json:"last_trade_at,omitempty"`
}

// TradeHistory is the user's filled trades.
type TradeHistory struct {
	GeneratedAt   time.Time      `json:"generated_at"`
	Market        string         `json:"market" jsonschema:"spot, margin, swap, futures or option"`
	Instrument    string         `json:"instrument,omitempty" jsonschema:"empty when every instrument of the market was read"`
	Period        string         `json:"period"`
	AmountsHidden bool           `json:"amounts_hidden,omitempty" jsonschema:"true when quantities and values were removed by the server's privacy setting"`
	Incomplete    bool           `json:"incomplete,omitempty" jsonschema:"true when the period has more than 1000 trades, so the oldest are missing; ask for a shorter period or one instrument"`
	TradesFound   int            `json:"trades_found"`
	TradesListed  int            `json:"trades_listed"`
	Summaries     []TradeSummary `json:"summaries" jsonschema:"one per instrument"`
	Trades        []Trade        `json:"trades" jsonschema:"newest first, at most limit"`
	Notes         []string       `json:"notes"`
}

func (h *TradeHistory) HideAmounts() {
	h.AmountsHidden = true
	for i := range h.Summaries {
		sum := &h.Summaries[i]
		sum.BoughtQuantity, sum.SoldQuantity, sum.SpentQuote, sum.ReceivedQuote = "", "", "", ""
		for j := range sum.Fees {
			sum.Fees[j].Amount = ""
		}
		for j := range sum.RealizedPnL {
			sum.RealizedPnL[j].Amount = ""
		}
	}
	for i := range h.Trades {
		t := &h.Trades[i]
		t.Quantity, t.Contracts, t.QuoteQuantity, t.Fee, t.RealizedPnL = "", "", "", "", ""
	}
}

func registerTradeHistoryTool(server *mcp.Server, s *service, annotations func(string) *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_trade_history",
		Description: "Get the user's filled OKX trades of the last 3 months for one instrument (BTC-USDT, BTC-USDT-SWAP) or every " +
			"instrument of a market (spot, swap, futures, margin, option): time, side, price, quantity, quote amount, fee and, for " +
			"derivatives, realized P&L, plus a summary per instrument (buys and sells, quantities, volume-weighted average prices, " +
			"fees, realized P&L). Without start_date it returns the most recent trades. A call reads at most 1000 trades. Spot " +
			"cost basis and realized P&L are not computed here; see get_buckets.",
		Annotations: annotations("OKX trade history"),
	}, s.getTradeHistory)
}

// tradeRow is one trade with the numbers the summary needs.
type tradeRow struct {
	view            Trade
	ms              int64
	billID          int64
	buy             bool
	qty, quote, fee *big.Rat
	pnl             *big.Rat
	base, quoteCcy  string
}

func (s *service) getTradeHistory(ctx context.Context, _ *mcp.CallToolRequest, in tradeHistoryInput) (*mcp.CallToolResult, TradeHistory, error) {
	var zero TradeHistory
	instID := strings.ToUpper(strings.TrimSpace(in.Instrument))
	if instID != "" && !instrumentPattern.MatchString(instID) {
		return nil, zero, fmt.Errorf("instrument must be an OKX instrument ID such as BTC-USDT or BTC-USDT-SWAP")
	}
	market := strings.ToLower(strings.TrimSpace(in.Market))
	instType, ok := markets[market]
	switch {
	case market == "" && instID != "":
		instType = instTypeOf(instID)
	case market == "":
		instType = okx.InstSpot
	case !ok:
		return nil, zero, fmt.Errorf("market must be spot, swap, futures, margin or option")
	}
	limit := in.Limit
	if limit == 0 {
		limit = defaultTradeLimit
	}
	if limit < 1 || limit > maxTradeLimit {
		return nil, zero, fmt.Errorf("limit must be between 1 and %d", maxTradeLimit)
	}
	now := s.opts.Now().UTC().Truncate(time.Millisecond)
	start, end, err := tradePeriod(in.StartDate, in.EndDate, now)
	if err != nil {
		return nil, zero, err
	}
	out := TradeHistory{GeneratedAt: now, Market: strings.ToLower(instType), Instrument: instID, Notes: []string{},
		Summaries: []TradeSummary{}, Trades: []Trade{}}
	if retained := now.AddDate(0, -tradeRetentionMonths, 0); !start.IsZero() && start.Before(retained) {
		if !end.After(retained) {
			return nil, zero, fmt.Errorf("OKX's trade history covers the last 3 months only; the whole period is older than %s", retained.Format(time.DateOnly))
		}
		start = retained
		out.Notes = append(out.Notes, fmt.Sprintf("OKX's trade history covers the last 3 months only, so the period starts at %s", retained.Format(time.RFC3339)))
	}
	if !start.IsZero() {
		out.Period = start.Format(time.RFC3339) + " to " + end.Format(time.RFC3339)
	} else {
		out.Period = "most recent trades"
	}

	if _, err := s.requireKey(ctx); err != nil {
		return nil, zero, err
	}
	fills, complete, err := s.readFills(ctx, okx.FillQuery{InstType: instType, InstID: instID, Begin: start, End: end},
		func(n int) bool { return start.IsZero() && n >= limit })
	if err != nil {
		return nil, zero, err
	}
	if !complete {
		if start.IsZero() {
			out.Notes = append(out.Notes, "older trades exist; pass start_date to read a specific period")
		} else {
			out.Incomplete = true
		}
	}

	var instruments map[string]okx.Instrument
	if instType == okx.InstSwap || instType == okx.InstFutures {
		if instruments, err = s.instrumentsOf(ctx, instType); err != nil {
			out.Notes = append(out.Notes, "contract sizes could not be read, so quantities are in contracts only: "+err.Error())
		}
	}
	rows := make([]tradeRow, 0, len(fills))
	for _, f := range fills {
		rows = append(rows, newTradeRow(f, instruments[f.InstID]))
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].ms != rows[j].ms {
			return rows[i].ms > rows[j].ms
		}
		return rows[i].billID > rows[j].billID
	})
	out.Summaries = summarizeTrades(rows)
	out.TradesFound = len(rows)
	for i := 0; i < len(rows) && i < limit; i++ {
		out.Trades = append(out.Trades, rows[i].view)
	}
	out.TradesListed = len(out.Trades)
	if s.opts.HideAmounts {
		out.HideAmounts()
	}
	return nil, out, nil
}

// readFills pages backwards through fills-history until OKX has no more, enough
// were read, or maxFillPages is reached. It reports whether every fill of the
// query was read.
func (s *service) readFills(ctx context.Context, q okx.FillQuery, enough func(int) bool) ([]okx.Fill, bool, error) {
	var all []okx.Fill
	for page := 0; page < maxFillPages; page++ {
		if page > 0 {
			select {
			case <-ctx.Done():
				return nil, false, ctx.Err()
			case <-time.After(s.opts.pageDelay):
			}
		}
		fills, err := s.ex.Fills(ctx, q)
		if err != nil {
			return nil, false, fmt.Errorf("trade history: %w", err)
		}
		all = append(all, fills...)
		if len(fills) < okx.PageSize {
			return all, true, nil
		}
		if enough != nil && enough(len(all)) {
			return all, false, nil
		}
		q.After = fills[len(fills)-1].BillID
	}
	return all, false, nil
}

// tradePeriod parses the optional period. Both zero means "most recent".
// A bare end date covers that whole UTC day.
func tradePeriod(startText, endText string, now time.Time) (time.Time, time.Time, error) {
	startText, endText = strings.TrimSpace(startText), strings.TrimSpace(endText)
	if startText == "" {
		if endText != "" {
			return time.Time{}, time.Time{}, fmt.Errorf("end_date needs a start_date")
		}
		return time.Time{}, time.Time{}, nil
	}
	start, _, err := parseTradeTime(startText)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("start_date: %w", err)
	}
	end := now
	if endText != "" {
		var dateOnly bool
		if end, dateOnly, err = parseTradeTime(endText); err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("end_date: %w", err)
		}
		if dateOnly {
			end = end.Add(24*time.Hour - time.Millisecond)
		}
	}
	if end.After(now) {
		end = now
	}
	if !start.Before(end) {
		return time.Time{}, time.Time{}, fmt.Errorf("start_date must be before end_date and not in the future")
	}
	return start, end, nil
}

func parseTradeTime(s string) (time.Time, bool, error) {
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return t.UTC(), true, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC().Truncate(time.Millisecond), false, nil
	}
	return time.Time{}, false, fmt.Errorf("use YYYY-MM-DD or an RFC 3339 time such as 2026-10-01T00:00:00Z")
}

// newTradeRow converts a fill. Derivatives sizes are contracts: linear
// contracts are ctVal base units priced in the settlement asset, inverse ones
// ctVal USD each.
func newTradeRow(f okx.Fill, inst okx.Instrument) tradeRow {
	r := tradeRow{buy: strings.EqualFold(f.Side, "buy"), pnl: nil}
	r.ms, _ = strconv.ParseInt(strings.TrimSpace(string(f.Ts)), 10, 64)
	r.billID, _ = strconv.ParseInt(strings.TrimSpace(f.BillID), 10, 64)
	price, size := decimal(f.FillPx), decimal(f.FillSz)
	r.view = Trade{Time: millisToRFC3339(f.Ts), Instrument: f.InstID, Side: strings.ToLower(f.Side), PositionSide: f.PosSide,
		Price: string(f.FillPx), FeeAsset: f.FeeCcy, Maker: f.ExecType == "M", OrderID: f.OrdID, TradeID: f.TradeID}
	switch f.InstType {
	case okx.InstSpot, okx.InstMargin:
		r.base, r.quoteCcy = baseQuote(f.InstID)
		r.qty = size
		r.view.Quantity = string(f.FillSz)
	default:
		r.view.Contracts = string(f.FillSz)
		ctVal := decimal(inst.CtVal)
		switch {
		case ctVal != nil && inst.CtType == "linear":
			r.base, r.quoteCcy = inst.CtValCcy, inst.SettleCcy
			r.qty = mul(size, ctVal)
		case ctVal != nil && inst.CtType == "inverse" && price != nil && price.Sign() > 0:
			r.base, r.quoteCcy = inst.CtValCcy, "USD"
			if usd := mul(size, ctVal); usd != nil {
				r.quote = usd
				r.qty = new(big.Rat).Quo(usd, price)
			}
		}
		if pnl := decimal(f.FillPnl); pnl != nil && pnl.Sign() != 0 {
			r.pnl = pnl
			r.view.RealizedPnL = string(f.FillPnl)
		}
	}
	if r.qty != nil && r.view.Quantity == "" {
		r.view.Quantity = portfolio.FormatDecimal(r.qty, 16)
	}
	if r.quote == nil {
		r.quote = mul(r.qty, price)
	}
	if r.quote != nil {
		r.view.QuoteQuantity = portfolio.FormatDecimal(r.quote, 8)
	}
	if fee := decimal(f.Fee); fee != nil && fee.Sign() != 0 {
		// OKX reports fees as negative and rebates as positive.
		r.fee = new(big.Rat).Neg(fee)
		r.view.Fee = portfolio.FormatDecimal(r.fee, 16)
	}
	return r
}

func summarizeTrades(rows []tradeRow) []TradeSummary {
	type acc struct {
		sum                           TradeSummary
		bought, sold, spent, received *big.Rat
		fees, pnl                     map[string]*big.Rat
	}
	byInst := map[string]*acc{}
	var order []string
	add := func(m map[string]*big.Rat, asset string, n *big.Rat) {
		if asset == "" || n == nil {
			return
		}
		if m[asset] == nil {
			m[asset] = new(big.Rat)
		}
		m[asset].Add(m[asset], n)
	}
	orZero := func(n *big.Rat) *big.Rat {
		if n == nil {
			return new(big.Rat)
		}
		return n
	}
	// rows are newest first, so the first row seen is the last trade.
	for _, r := range rows {
		a := byInst[r.view.Instrument]
		if a == nil {
			a = &acc{sum: TradeSummary{Instrument: r.view.Instrument, BaseAsset: r.base, QuoteAsset: r.quoteCcy, Fees: []AssetAmount{},
				LastTradeAt: r.view.Time}, bought: new(big.Rat), sold: new(big.Rat), spent: new(big.Rat), received: new(big.Rat),
				fees: map[string]*big.Rat{}, pnl: map[string]*big.Rat{}}
			byInst[r.view.Instrument] = a
			order = append(order, r.view.Instrument)
		}
		a.sum.Trades++
		a.sum.FirstTradeAt = r.view.Time
		if r.buy {
			a.sum.Buys++
			a.bought.Add(a.bought, orZero(r.qty))
			a.spent.Add(a.spent, orZero(r.quote))
		} else {
			a.sum.Sells++
			a.sold.Add(a.sold, orZero(r.qty))
			a.received.Add(a.received, orZero(r.quote))
		}
		add(a.fees, r.view.FeeAsset, r.fee)
		pnlAsset := r.quoteCcy
		if pnlAsset == "USD" {
			pnlAsset = r.base // inverse contracts settle in the base asset
		}
		add(a.pnl, pnlAsset, r.pnl)
	}
	sort.Strings(order)
	out := make([]TradeSummary, 0, len(order))
	for _, inst := range order {
		a := byInst[inst]
		sum := a.sum
		sum.BoughtQuantity, sum.SoldQuantity = *fixed(a.bought, 16), *fixed(a.sold, 16)
		sum.SpentQuote, sum.ReceivedQuote = *fixed(a.spent, 8), *fixed(a.received, 8)
		if a.bought.Sign() > 0 && a.spent.Sign() > 0 {
			sum.AvgBuyPrice = rate(new(big.Rat).Quo(a.spent, a.bought))
		}
		if a.sold.Sign() > 0 && a.received.Sign() > 0 {
			sum.AvgSellPrice = rate(new(big.Rat).Quo(a.received, a.sold))
		}
		sum.Fees = assetAmounts(a.fees)
		if len(a.pnl) > 0 {
			sum.RealizedPnL = assetAmounts(a.pnl)
		}
		out = append(out, sum)
	}
	return out
}

func assetAmounts(m map[string]*big.Rat) []AssetAmount {
	out := make([]AssetAmount, 0, len(m))
	for asset, n := range m {
		out = append(out, AssetAmount{Asset: asset, Amount: *fixed(n, 8)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Asset < out[j].Asset })
	return out
}
