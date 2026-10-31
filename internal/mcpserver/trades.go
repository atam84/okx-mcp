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

	"ro-binance-mcp/internal/binance"
)

const (
	// Binance's maximum span of one trade-history request, bounds inclusive.
	spotTradeWindow    = 24 * time.Hour
	futuresTradeWindow = 7 * 24 * time.Hour
	// Spot needs one request (weight 20) per day of the period, so a period
	// is capped to keep a single call well inside the 6000/minute budget.
	maxSpotTradePeriod = 31 * 24 * time.Hour
	// Binance returns at most this many trades per request.
	binanceTradePage  = 1000
	defaultTradeLimit = 100
	maxTradeLimit     = 500
)

var symbolPattern = regexp.MustCompile(`^[\p{L}\p{N}]{2,30}$`)

type tradeHistoryInput struct {
	Symbol    string `json:"symbol" jsonschema:"trading pair, for example BTCUSDT or ETHBTC; Binance only returns trades per pair"`
	Market    string `json:"market,omitempty" jsonschema:"spot (default) or futures for USDⓈ-M Futures"`
	StartDate string `json:"start_date,omitempty" jsonschema:"start of the period as YYYY-MM-DD (UTC) or an RFC 3339 time; omit for the most recent trades"`
	EndDate   string `json:"end_date,omitempty" jsonschema:"end of the period as YYYY-MM-DD (inclusive, UTC) or an RFC 3339 time; defaults to now; needs start_date"`
	Limit     int    `json:"limit,omitempty" jsonschema:"maximum number of trades to list, newest first; default 100, at most 500; the summary always covers every trade found"`
}

// Trade is one filled trade of the requested pair.
type Trade struct {
	Time          string `json:"time"`
	Side          string `json:"side" jsonschema:"BUY or SELL"`
	PositionSide  string `json:"position_side,omitempty" jsonschema:"futures only: BOTH in one-way mode; LONG or SHORT in hedge mode"`
	Price         string `json:"price" jsonschema:"in the quote asset"`
	Quantity      string `json:"quantity,omitempty" jsonschema:"in the base asset"`
	QuoteQuantity string `json:"quote_quantity,omitempty" jsonschema:"price times quantity, in the quote asset"`
	Fee           string `json:"fee,omitempty"`
	FeeAsset      string `json:"fee_asset,omitempty"`
	RealizedPnL   string `json:"realized_pnl,omitempty" jsonschema:"futures only: realized P&L of this fill in the margin asset, as Binance reports it; fees are separate"`
	Maker         bool   `json:"maker" jsonschema:"true when the trade filled one of the user's resting orders"`
	OrderID       string `json:"order_id"`
	TradeID       string `json:"trade_id"`
}

type AssetAmount struct {
	Asset  string `json:"asset"`
	Amount string `json:"amount,omitempty"`
}

// TradeSummary covers every trade found, not only the listed ones.
type TradeSummary struct {
	Trades         int           `json:"trades"`
	Buys           int           `json:"buys"`
	Sells          int           `json:"sells"`
	BoughtQuantity string        `json:"bought_quantity,omitempty" jsonschema:"base asset bought"`
	SoldQuantity   string        `json:"sold_quantity,omitempty" jsonschema:"base asset sold"`
	SpentQuote     string        `json:"spent_quote,omitempty" jsonschema:"quote asset paid for buys"`
	ReceivedQuote  string        `json:"received_quote,omitempty" jsonschema:"quote asset received for sells"`
	AvgBuyPrice    *string       `json:"avg_buy_price" jsonschema:"volume-weighted average buy price, in the quote asset"`
	AvgSellPrice   *string       `json:"avg_sell_price" jsonschema:"volume-weighted average sell price, in the quote asset"`
	Fees           []AssetAmount `json:"fees" jsonschema:"total commission paid, per asset"`
	RealizedPnL    []AssetAmount `json:"realized_pnl,omitempty" jsonschema:"futures only: total realized P&L per margin asset, as Binance reports it; fees are separate"`
	FirstTradeAt   string        `json:"first_trade_at,omitempty"`
	LastTradeAt    string        `json:"last_trade_at,omitempty"`
}

// TradeHistory is the user's filled trades of one pair.
type TradeHistory struct {
	GeneratedAt   time.Time    `json:"generated_at"`
	Market        string       `json:"market" jsonschema:"spot or futures (USDⓈ-M)"`
	Symbol        string       `json:"symbol"`
	BaseAsset     string       `json:"base_asset,omitempty"`
	QuoteAsset    string       `json:"quote_asset,omitempty"`
	Period        string       `json:"period"`
	AmountsHidden bool         `json:"amounts_hidden,omitempty" jsonschema:"true when quantities and values were removed by the server's privacy setting"`
	Incomplete    bool         `json:"incomplete,omitempty" jsonschema:"true when Binance's maximum of 1000 trades per request was reached for part of the period, so some trades are missing; ask for a shorter period"`
	TradesFound   int          `json:"trades_found"`
	TradesListed  int          `json:"trades_listed"`
	Summary       TradeSummary `json:"summary"`
	Trades        []Trade      `json:"trades" jsonschema:"newest first, at most limit"`
	Notes         []string     `json:"notes"`
}

func (h *TradeHistory) HideAmounts() {
	h.AmountsHidden = true
	sum := &h.Summary
	sum.BoughtQuantity, sum.SoldQuantity, sum.SpentQuote, sum.ReceivedQuote = "", "", "", ""
	for i := range sum.Fees {
		sum.Fees[i].Amount = ""
	}
	for i := range sum.RealizedPnL {
		sum.RealizedPnL[i].Amount = ""
	}
	for i := range h.Trades {
		t := &h.Trades[i]
		t.Quantity, t.QuoteQuantity, t.Fee, t.RealizedPnL = "", "", "", ""
	}
}

func registerTradeHistoryTool(server *mcp.Server, s *service, annotations func(string) *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_trade_history",
		Description: "Get the user's filled Binance trades for one trading pair, Spot or USDⓈ-M Futures: time, side, price, quantity, " +
			"quote amount, fee and, for Futures, realized P&L, plus a summary (buys and sells, quantities, volume-weighted average " +
			"buy and sell prices, total fees, Futures realized P&L). Binance only returns trades per pair, so pass the pair symbol " +
			"such as BTCUSDT; if the user does not say which pair, ask, or try the asset against USDT, USDC and FDUSD. " +
			"Without start_date it returns the most recent trades (Futures: the last 7 days). Spot periods can span up to 31 days; " +
			"Futures trades are kept by Binance for 3 months. Spot realized P&L and cost basis are not computed. " +
			"Read-only: it cannot place or change orders.",
		Annotations: annotations("Binance trade history"),
	}, s.getTradeHistory)
}

// tradeRow is one trade in a market-independent form, with the numbers the
// summary needs.
type tradeRow struct {
	view     Trade
	ms       int64
	id       int64
	buy      bool
	qty      *big.Rat
	quote    *big.Rat
	fee      *big.Rat
	pnl      *big.Rat
	pnlAsset string
}

func (s *service) getTradeHistory(ctx context.Context, _ *mcp.CallToolRequest, in tradeHistoryInput) (*mcp.CallToolResult, TradeHistory, error) {
	var zero TradeHistory
	symbol := strings.ToUpper(strings.TrimSpace(in.Symbol))
	if !symbolPattern.MatchString(symbol) {
		return nil, zero, fmt.Errorf("symbol must be a Binance trading pair such as BTCUSDT (letters and digits only)")
	}
	market := strings.ToLower(strings.TrimSpace(in.Market))
	if market == "" {
		market = "spot"
	}
	if market != "spot" && market != "futures" {
		return nil, zero, fmt.Errorf("market must be spot or futures")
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

	out := TradeHistory{GeneratedAt: now, Market: market, Symbol: symbol, Notes: []string{}, Trades: []Trade{}}
	window := spotTradeWindow
	if market == "futures" {
		window = futuresTradeWindow
		// Binance keeps only the past 3 months of Futures trades.
		if retained := now.AddDate(0, -3, 0); !start.IsZero() && start.Before(retained) {
			if !end.After(retained) {
				return nil, zero, fmt.Errorf("Binance keeps USDⓈ-M Futures trades for 3 months only; the whole period is older than %s", retained.Format(time.DateOnly))
			}
			start = retained
			out.Notes = append(out.Notes, fmt.Sprintf("Binance keeps USDⓈ-M Futures trades for 3 months only, so the period starts at %s", retained.Format(time.RFC3339)))
		}
	} else if !start.IsZero() && end.Sub(start) > maxSpotTradePeriod {
		return nil, zero, fmt.Errorf("a Spot period can span at most 31 days (Binance serves one day per request); ask for a shorter period")
	}

	if err := s.requireReadOnlyKey(ctx); err != nil {
		return nil, zero, err
	}

	// Most recent trades: one request of the listing size. A period: one
	// request per window, newest first, each up to Binance's page size.
	queries := []binance.TradeQuery{{Symbol: symbol, Limit: limit}}
	if !start.IsZero() {
		queries = queries[:0]
		for _, w := range tradeWindows(start, end, window) {
			queries = append(queries, binance.TradeQuery{Symbol: symbol, Start: w[0], End: w[1], Limit: binanceTradePage})
		}
		out.Period = start.Format(time.RFC3339) + " to " + end.Format(time.RFC3339)
	} else if market == "futures" {
		out.Period = "last 7 days (Binance's default)"
	} else {
		out.Period = "most recent trades"
	}

	var rows []tradeRow
	for _, q := range queries {
		var page []tradeRow
		if market == "spot" {
			trades, err := s.ex.SpotTrades(ctx, q)
			if err != nil {
				return nil, zero, fmt.Errorf("spot trades: %w", err)
			}
			for _, t := range trades {
				page = append(page, spotTradeRow(t))
			}
		} else {
			trades, err := s.ex.FuturesTrades(ctx, q)
			if err != nil {
				return nil, zero, fmt.Errorf("futures trades: %w", err)
			}
			for _, t := range trades {
				page = append(page, futuresTradeRow(t))
			}
		}
		if !start.IsZero() && len(page) >= binanceTradePage {
			out.Incomplete = true
		}
		if start.IsZero() && len(page) >= limit {
			out.Notes = append(out.Notes, "older trades exist; pass start_date to read a specific period")
		}
		rows = append(rows, page...)
	}

	if market == "spot" {
		// Labels only: the pair may be delisted, and a failure here must not
		// hide the trades.
		if m, err := s.market(ctx); err == nil {
			if sym, ok := m.symbols[symbol]; ok {
				out.BaseAsset, out.QuoteAsset = sym.BaseAsset, sym.QuoteAsset
			}
		}
	}

	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].ms != rows[j].ms {
			return rows[i].ms > rows[j].ms
		}
		return rows[i].id > rows[j].id
	})
	out.Summary = summarizeTrades(rows)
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

// tradeWindows splits [start, end] into spans no longer than size, newest
// first. Binance treats both bounds as inclusive, so consecutive spans are
// 1 ms apart and never overlap.
func tradeWindows(start, end time.Time, size time.Duration) [][2]time.Time {
	var out [][2]time.Time
	for hi := end; !hi.Before(start); {
		lo := hi.Add(-size + time.Millisecond)
		if lo.Before(start) {
			lo = start
		}
		out = append(out, [2]time.Time{lo, hi})
		hi = lo.Add(-time.Millisecond)
	}
	return out
}

func spotTradeRow(t binance.SpotTrade) tradeRow {
	buy := isTrue(t.IsBuyer)
	side := "SELL"
	if buy {
		side = "BUY"
	}
	return newTradeRow(Trade{
		Time: millisToRFC3339(t.Time), Side: side, Price: string(t.Price), Quantity: string(t.Qty),
		QuoteQuantity: string(t.QuoteQty), Fee: string(t.Commission), FeeAsset: t.CommissionAsset,
		Maker: isTrue(t.IsMaker), OrderID: string(t.OrderID), TradeID: string(t.ID),
	}, t.Time, buy, t.Price, t.Qty, t.QuoteQty, t.Commission, "", "")
}

func futuresTradeRow(t binance.FuturesTrade) tradeRow {
	side := strings.ToUpper(t.Side)
	if side == "" {
		side = "SELL"
		if isTrue(t.Buyer) {
			side = "BUY"
		}
	}
	return newTradeRow(Trade{
		Time: millisToRFC3339(t.Time), Side: side, PositionSide: t.PositionSide, Price: string(t.Price),
		Quantity: string(t.Qty), QuoteQuantity: string(t.QuoteQty), Fee: string(t.Commission), FeeAsset: t.CommissionAsset,
		RealizedPnL: string(t.RealizedPnl), Maker: isTrue(t.Maker), OrderID: string(t.OrderID), TradeID: string(t.ID),
	}, t.Time, side == "BUY", t.Price, t.Qty, t.QuoteQty, t.Commission, t.RealizedPnl, t.MarginAsset)
}

func newTradeRow(view Trade, ms binance.Text, buy bool, price, qty, quote, fee, pnl binance.Text, pnlAsset string) tradeRow {
	r := tradeRow{view: view, buy: buy, qty: decimal(qty), quote: decimal(quote), fee: decimal(fee), pnl: decimal(pnl), pnlAsset: pnlAsset}
	r.ms, _ = strconv.ParseInt(strings.TrimSpace(string(ms)), 10, 64)
	r.id, _ = strconv.ParseInt(strings.TrimSpace(view.TradeID), 10, 64)
	if (r.quote == nil || r.quote.Sign() == 0) && r.qty != nil {
		// Binance reports quoteQty for Spot and USDⓈ-M; fall back to price × qty.
		if p := decimal(price); p != nil {
			r.quote = new(big.Rat).Mul(p, r.qty)
		}
	}
	return r
}

func summarizeTrades(rows []tradeRow) TradeSummary {
	sum := TradeSummary{Trades: len(rows), Fees: []AssetAmount{}}
	bought, sold, spent, received := new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat)
	fees, pnl := map[string]*big.Rat{}, map[string]*big.Rat{}
	add := func(m map[string]*big.Rat, asset string, n *big.Rat) {
		if asset == "" || n == nil {
			return
		}
		if m[asset] == nil {
			m[asset] = new(big.Rat)
		}
		m[asset].Add(m[asset], n)
	}
	for _, r := range rows {
		qty, quote := r.qty, r.quote
		if qty == nil {
			qty = new(big.Rat)
		}
		if quote == nil {
			quote = new(big.Rat)
		}
		if r.buy {
			sum.Buys++
			bought.Add(bought, qty)
			spent.Add(spent, quote)
		} else {
			sum.Sells++
			sold.Add(sold, qty)
			received.Add(received, quote)
		}
		add(fees, r.view.FeeAsset, r.fee)
		add(pnl, r.pnlAsset, r.pnl)
	}
	if len(rows) == 0 {
		return sum
	}
	sum.FirstTradeAt, sum.LastTradeAt = rows[len(rows)-1].view.Time, rows[0].view.Time
	sum.BoughtQuantity, sum.SoldQuantity = *fixed(bought, 16), *fixed(sold, 16)
	sum.SpentQuote, sum.ReceivedQuote = *fixed(spent, 8), *fixed(received, 8)
	if bought.Sign() > 0 {
		sum.AvgBuyPrice = rate(new(big.Rat).Quo(spent, bought))
	}
	if sold.Sign() > 0 {
		sum.AvgSellPrice = rate(new(big.Rat).Quo(received, sold))
	}
	sum.Fees = assetAmounts(fees)
	if len(pnl) > 0 {
		sum.RealizedPnL = assetAmounts(pnl)
	}
	return sum
}

func assetAmounts(m map[string]*big.Rat) []AssetAmount {
	out := make([]AssetAmount, 0, len(m))
	for asset, n := range m {
		out = append(out, AssetAmount{Asset: asset, Amount: *fixed(n, 8)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Asset < out[j].Asset })
	return out
}
