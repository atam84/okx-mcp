package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"ro-binance-mcp/internal/binance"
	"ro-binance-mcp/internal/buckets"
	"ro-binance-mcp/internal/portfolio"
)

const (
	maxReportWeeks = 12
	bucketsHint    = "run `ro-binance-mcp buckets set -core BTC,ETH -trading SOL,USDT` in a terminal to create it (the MCP server cannot change it)"
)

// BucketAsset is one asset of a bucket.
type BucketAsset struct {
	Asset     string  `json:"asset"`
	Quantity  string  `json:"quantity,omitempty"`
	PriceUSDT *string `json:"price_usdt"`
	ValueUSDT *string `json:"value_usdt"`
	BucketPct *string `json:"bucket_pct" jsonschema:"share of this bucket's valued total, in percent"`
}

// BucketView is one bucket's holdings.
type BucketView struct {
	Name           string        `json:"name" jsonschema:"core (long term), trading, or unassigned (held but in neither list)"`
	ValueUSDT      string        `json:"value_usdt,omitempty"`
	PortfolioPct   *string       `json:"portfolio_pct" jsonschema:"share of the valued portfolio, in percent"`
	Assets         []BucketAsset `json:"assets"`
	UnpricedAssets []string      `json:"unpriced_assets"`
	NotHeld        []string      `json:"not_held,omitempty" jsonschema:"assets listed in this bucket that the account does not hold"`
}

// TradingWeek is one week's realized trading result.
type TradingWeek struct {
	WeekStart    string  `json:"week_start" jsonschema:"Monday 00:00 UTC; a week runs to Sunday"`
	InProgress   bool    `json:"in_progress,omitempty"`
	RealizedPnL  string  `json:"realized_pnl_usdt,omitempty"`
	TargetPct    *string `json:"target_pct" jsonschema:"realized P&L as a percentage of the weekly target; null without a target"`
	ClosedOrders int     `json:"closed_sell_orders"`
	Wins         int     `json:"wins"`
	Losses       int     `json:"losses"`
	FeesUSDT     string  `json:"fees_usdt,omitempty" jsonschema:"commission paid on buys and sells that week; already included in realized P&L"`
}

// TradingPosition is one trading asset measured from its opening.
type TradingPosition struct {
	Asset             string   `json:"asset"`
	Cash              bool     `json:"cash,omitempty" jsonschema:"a stablecoin: the trading bucket's cash, with no P&L"`
	Since             string   `json:"since"`
	OpeningQuantity   string   `json:"opening_quantity,omitempty"`
	OpeningPriceUSDT  string   `json:"opening_price_usdt"`
	Quantity          string   `json:"quantity,omitempty" jsonschema:"held now across Spot, Funding and Simple Earn Flexible"`
	TrackedQuantity   string   `json:"tracked_quantity,omitempty" jsonschema:"opening quantity plus buys minus sells since then"`
	UntrackedQuantity string   `json:"untracked_quantity,omitempty" jsonschema:"held now minus tracked: Earn interest, deposits or Convert if positive, withdrawals or transfers if negative; not part of P&L"`
	AvgCostUSDT       *string  `json:"avg_cost_usdt" jsonschema:"average cost of the tracked quantity, starting from the opening price"`
	PriceUSDT         *string  `json:"price_usdt"`
	ValueUSDT         *string  `json:"value_usdt"`
	RealizedPnL       string   `json:"realized_pnl_usdt,omitempty"`
	UnrealizedPnL     *string  `json:"unrealized_pnl_usdt"`
	UnrealizedPct     *string  `json:"unrealized_pct"`
	ClosedOrders      int      `json:"closed_sell_orders"`
	Wins              int      `json:"wins"`
	PairsRead         []string `json:"pairs_read,omitempty"`
	Incomplete        bool     `json:"incomplete,omitempty" jsonschema:"true when Binance's 1000 most recent trades of a pair did not reach back to the opening, so older trades are missing"`
}

// TradingPerformance is the trading bucket measured from its openings.
type TradingPerformance struct {
	Since            string            `json:"since" jsonschema:"earliest opening of a trading asset"`
	WeeklyTargetUSDT string            `json:"weekly_target_usdt,omitempty"`
	ValueUSDT        string            `json:"value_usdt,omitempty"`
	OpeningValueUSDT string            `json:"opening_value_usdt,omitempty" jsonschema:"opening quantities at opening prices; the difference from value_usdt also includes transfers in and out"`
	CashUSDT         string            `json:"cash_usdt,omitempty" jsonschema:"stablecoins in the trading bucket"`
	CashPct          *string           `json:"cash_pct" jsonschema:"stablecoins' share of the trading bucket, in percent"`
	RealizedPnL      string            `json:"realized_pnl_usdt,omitempty"`
	UnrealizedPnL    string            `json:"unrealized_pnl_usdt,omitempty"`
	TotalPnL         string            `json:"total_pnl_usdt,omitempty"`
	ClosedOrders     int               `json:"closed_sell_orders"`
	Wins             int               `json:"wins"`
	Losses           int               `json:"losses"`
	Weeks            []TradingWeek     `json:"weeks" jsonschema:"newest first, at most 12, including weeks with no sales"`
	Positions        []TradingPosition `json:"positions"`
	Incomplete       bool              `json:"incomplete,omitempty"`
}

// BucketReport is the portfolio split into buckets, with trading performance.
type BucketReport struct {
	GeneratedAt        time.Time          `json:"generated_at"`
	ConfigFile         string             `json:"config_file"`
	QuoteCurrency      string             `json:"quote_currency"`
	PriceSource        string             `json:"price_source"`
	AmountsHidden      bool               `json:"amounts_hidden,omitempty" jsonschema:"true when quantities, values and P&L amounts were removed by the server's privacy setting"`
	TotalEstimatedUSDT string             `json:"total_estimated_usdt,omitempty"`
	Buckets            []BucketView       `json:"buckets"`
	Trading            TradingPerformance `json:"trading"`
	Notes              []string           `json:"notes"`
}

func (r *BucketReport) HideAmounts() {
	r.AmountsHidden = true
	r.TotalEstimatedUSDT = ""
	for i := range r.Buckets {
		b := &r.Buckets[i]
		b.ValueUSDT = ""
		for j := range b.Assets {
			b.Assets[j].Quantity, b.Assets[j].ValueUSDT = "", nil
		}
	}
	t := &r.Trading
	t.WeeklyTargetUSDT, t.ValueUSDT, t.OpeningValueUSDT, t.CashUSDT = "", "", "", ""
	t.RealizedPnL, t.UnrealizedPnL, t.TotalPnL = "", "", ""
	for i := range t.Weeks {
		t.Weeks[i].RealizedPnL, t.Weeks[i].FeesUSDT = "", ""
	}
	for i := range t.Positions {
		p := &t.Positions[i]
		p.OpeningQuantity, p.Quantity, p.TrackedQuantity, p.UntrackedQuantity = "", "", "", ""
		p.ValueUSDT, p.RealizedPnL, p.UnrealizedPnL = nil, "", nil
	}
}

func registerBucketsTool(server *mcp.Server, s *service, annotations func(string) *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_buckets",
		Description: "Get the user's portfolio split into a long-term core bucket and a trading bucket, as the user configured " +
			"locally with `ro-binance-mcp buckets set`: each bucket's value, share and assets, plus held assets in neither list. " +
			"For the trading bucket it reports realized P&L per week (Monday to Sunday, UTC) against the weekly target, closed " +
			"sell orders with wins and losses, fees, the stablecoin (cash) share, and per asset the average cost, unrealized P&L and " +
			"quantity that came from outside trades. P&L is measured with average cost from each trading asset's opening position, " +
			"priced when it joined the trading bucket, from its trades against USDT, USDC and FDUSD. Use this for questions about " +
			"the core/trading split, weekly trading results or progress toward the weekly target. Read-only: it cannot change the split.",
		Annotations: annotations("Binance core and trading buckets"),
	}, s.getBuckets)
}

func (s *service) bucketsFile() (string, error) {
	if s.opts.BucketsFile != "" {
		return s.opts.BucketsFile, nil
	}
	return buckets.DefaultPath()
}

// loadPortfolio reads Spot and Funding and values them, with the market data used.
func (s *service) loadPortfolio(ctx context.Context) (portfolio.Portfolio, marketData, error) {
	account, err := s.ex.SpotAccount(ctx)
	if err != nil {
		return portfolio.Portfolio{}, marketData{}, fmt.Errorf("spot balances: %w", err)
	}
	funding, err := s.ex.FundingAssets(ctx)
	if err != nil {
		return portfolio.Portfolio{}, marketData{}, fmt.Errorf("funding balances: %w", err)
	}
	m, err := s.market(ctx)
	if err != nil {
		return portfolio.Portfolio{}, marketData{}, err
	}
	p, err := portfolio.BuildPortfolio([]portfolio.Wallet{
		{Name: "spot", Balances: account.Balances},
		{Name: "funding", Balances: funding},
	}, m.graph, s.opts.Now())
	return p, m, err
}

// heldAsset is one portfolio holding in numbers.
type heldAsset struct {
	qty, price, value *big.Rat
}

func parseRat(s string) *big.Rat {
	n, ok := new(big.Rat).SetString(strings.TrimSpace(s))
	if !ok {
		return nil
	}
	return n
}

func parseRatPtr(s *string) *big.Rat {
	if s == nil {
		return nil
	}
	return parseRat(*s)
}

func usdt(n *big.Rat) string { return *fixed(n, 2) }

func pctOf(part, whole *big.Rat) *string {
	if part == nil || whole == nil || whole.Sign() == 0 {
		return nil
	}
	return fixed(new(big.Rat).Quo(new(big.Rat).Mul(part, big.NewRat(100, 1)), whole), 2)
}

func (s *service) getBuckets(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, BucketReport, error) {
	var zero BucketReport
	path, err := s.bucketsFile()
	if err != nil {
		return nil, zero, err
	}
	cfg, err := buckets.Load(path)
	if errors.Is(err, buckets.ErrNotConfigured) {
		return nil, zero, fmt.Errorf("%w (%s): %s", err, path, bucketsHint)
	}
	if err != nil {
		return nil, zero, err
	}
	if err := s.requireReadOnlyKey(ctx); err != nil {
		return nil, zero, err
	}
	p, m, err := s.loadPortfolio(ctx)
	if err != nil {
		return nil, zero, err
	}
	now := s.opts.Now().UTC()
	report := BucketReport{
		GeneratedAt: now, ConfigFile: path, QuoteCurrency: p.QuoteCurrency, PriceSource: p.PriceSource,
		TotalEstimatedUSDT: p.TotalEstimatedUSDT, Notes: []string{},
	}

	held := map[string]heldAsset{}
	views := map[string]*BucketView{}
	order := []string{"core", "trading", "unassigned"}
	for _, name := range order {
		views[name] = &BucketView{Name: name, Assets: []BucketAsset{}, UnpricedAssets: []string{}}
	}
	bucketTotals := map[string]*big.Rat{"core": new(big.Rat), "trading": new(big.Rat), "unassigned": new(big.Rat)}
	for _, h := range p.Holdings {
		name := cfg.Bucket(h.Asset)
		v := views[name]
		held[h.Asset] = heldAsset{qty: parseRat(h.Quantity), price: parseRatPtr(h.PriceUSDT), value: parseRatPtr(h.ValueUSDT)}
		v.Assets = append(v.Assets, BucketAsset{Asset: h.Asset, Quantity: h.Quantity, PriceUSDT: h.PriceUSDT, ValueUSDT: h.ValueUSDT})
		if !h.Valued {
			v.UnpricedAssets = append(v.UnpricedAssets, h.Asset)
			continue
		}
		bucketTotals[name].Add(bucketTotals[name], held[h.Asset].value)
	}
	total := parseRat(p.TotalEstimatedUSDT)
	for name, list := range map[string][]string{"core": cfg.Core, "trading": cfg.Trading} {
		for _, a := range list {
			if _, ok := held[a]; !ok {
				views[name].NotHeld = append(views[name].NotHeld, a)
			}
		}
	}
	for _, name := range order {
		v := views[name]
		v.ValueUSDT = usdt(bucketTotals[name])
		v.PortfolioPct = pctOf(bucketTotals[name], total)
		for i := range v.Assets {
			v.Assets[i].BucketPct = pctOf(parseRatPtr(v.Assets[i].ValueUSDT), bucketTotals[name])
		}
		sort.Strings(v.NotHeld)
		report.Buckets = append(report.Buckets, *v)
	}

	trading, notes, err := s.tradingPerformance(ctx, cfg, held, m, bucketTotals["trading"], now)
	if err != nil {
		return nil, zero, err
	}
	report.Trading = trading
	report.Notes = append(report.Notes, notes...)
	if s.opts.HideAmounts {
		report.HideAmounts()
	}
	return nil, report, nil
}

func (s *service) tradingPerformance(ctx context.Context, cfg buckets.Config, held map[string]heldAsset, m marketData,
	bucketValue *big.Rat, now time.Time) (TradingPerformance, []string, error) {
	t := TradingPerformance{WeeklyTargetUSDT: cfg.WeeklyTargetUSDT, ValueUSDT: usdt(bucketValue), Weeks: []TradingWeek{}, Positions: []TradingPosition{}}
	notes := []string{
		"Trading P&L uses average cost starting from each asset's opening position, priced when it joined the trading bucket; " +
			"realized P&L includes fees, and a sale below the average cost counts as a loss",
		"Only trades against USDT, USDC and FDUSD are read; coins moved by Convert, deposits, withdrawals or Earn interest are not trades " +
			"and appear as untracked_quantity",
	}
	realized, unrealized, cash, opening := new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat)
	var since time.Time
	var sales []buckets.Sale
	var fees []buckets.DatedAmount
	feesInOtherAssets := false
	for _, asset := range cfg.Trading {
		o := cfg.Openings[asset]
		openQty, openPrice := parseRat(o.Quantity), parseRat(o.PriceUSDT)
		opening.Add(opening, new(big.Rat).Mul(openQty, openPrice))
		if since.IsZero() || o.Since.Before(since) {
			since = o.Since
		}
		h := held[asset]
		qty := h.qty
		if qty == nil {
			qty = new(big.Rat)
		}
		price := h.price
		if price == nil {
			if r, _, ok := m.graph.QuoteRate(asset); ok {
				price = r
			}
		}
		pos := TradingPosition{Asset: asset, Since: o.Since.UTC().Format(time.RFC3339), OpeningQuantity: o.Quantity,
			OpeningPriceUSDT: o.PriceUSDT, Quantity: *fixed(qty, 8)}
		if price != nil {
			pos.PriceUSDT = rate(price)
			pos.ValueUSDT = fixed(new(big.Rat).Mul(qty, price), 2)
		}
		if buckets.IsCash(asset) {
			pos.Cash = true
			if price != nil {
				cash.Add(cash, new(big.Rat).Mul(qty, price))
			}
			t.Positions = append(t.Positions, pos)
			continue
		}

		fills, pairs, incomplete, otherFees, err := s.tradingFills(ctx, asset, o.Since, m)
		if err != nil {
			return TradingPerformance{}, nil, err
		}
		feesInOtherAssets = feesInOtherAssets || otherFees
		pos.PairsRead, pos.Incomplete = pairs, incomplete
		t.Incomplete = t.Incomplete || incomplete
		l := buckets.Replay(openQty, openPrice, fills)
		pos.TrackedQuantity = *fixed(l.Quantity, 8)
		pos.UntrackedQuantity = *fixed(new(big.Rat).Sub(qty, l.Quantity), 8)
		pos.RealizedPnL = usdt(l.Realized)
		realized.Add(realized, l.Realized)
		if avg := l.AvgCost(); avg != nil {
			pos.AvgCostUSDT = rate(avg)
			if price != nil {
				// Only quantity both held and tracked has a known cost.
				covered := new(big.Rat).Set(qty)
				if l.Quantity.Cmp(covered) < 0 {
					covered.Set(l.Quantity)
				}
				u := new(big.Rat).Mul(new(big.Rat).Sub(price, avg), covered)
				unrealized.Add(unrealized, u)
				pos.UnrealizedPnL = fixed(u, 2)
				pos.UnrealizedPct = pctChange(price, avg)
			}
		}
		if l.Unmatched.Sign() > 0 {
			notes = append(notes, fmt.Sprintf("%s: %s sold beyond the tracked quantity has no cost and is left out of realized P&L",
				asset, *fixed(l.Unmatched, 8)))
		}
		for _, sale := range l.Sales {
			pos.ClosedOrders++
			if sale.PnL.Sign() > 0 {
				pos.Wins++
			}
		}
		sales = append(sales, l.Sales...)
		fees = append(fees, l.Fees...)
		t.Positions = append(t.Positions, pos)
	}
	if feesInOtherAssets {
		notes = append(notes, "Fees paid in BNB or another asset are valued at today's price")
	}
	if t.Incomplete {
		notes = append(notes, "Some pairs have more than 1000 trades since their opening; the oldest are missing, so P&L is incomplete")
	}
	if !since.IsZero() {
		t.Since = since.UTC().Format(time.RFC3339)
	}
	t.OpeningValueUSDT = usdt(opening)
	t.CashUSDT, t.CashPct = usdt(cash), pctOf(cash, bucketValue)
	t.RealizedPnL, t.UnrealizedPnL = usdt(realized), usdt(unrealized)
	t.TotalPnL = usdt(new(big.Rat).Add(realized, unrealized))
	for _, sale := range sales {
		t.ClosedOrders++
		if sale.PnL.Sign() > 0 {
			t.Wins++
		} else {
			t.Losses++
		}
	}
	target := parseRat(cfg.WeeklyTargetUSDT)
	if !since.IsZero() {
		current := buckets.WeekStart(now)
		for _, w := range buckets.Weekly(sales, fees, since, now, maxReportWeeks) {
			week := TradingWeek{WeekStart: w.Start.Format(time.DateOnly), InProgress: w.Start.Equal(current),
				RealizedPnL: usdt(w.Realized), ClosedOrders: w.Orders, Wins: w.Wins, Losses: w.Losses, FeesUSDT: usdt(w.Fees)}
			if target != nil && target.Sign() > 0 {
				week.TargetPct = pctOf(w.Realized, target)
			}
			t.Weeks = append(t.Weeks, week)
		}
	}
	return t, notes, nil
}

// tradingFills reads asset's trades against each stablecoin pair that exists,
// keeping those after since, with amounts in USDT.
func (s *service) tradingFills(ctx context.Context, asset string, since time.Time, m marketData) ([]buckets.Fill, []string, bool, bool, error) {
	var fills []buckets.Fill
	pairs := []string{}
	incomplete, otherFees := false, false
	for _, q := range buckets.Stablecoins {
		symbol := asset + q
		if sym, ok := m.symbols[symbol]; !ok || sym.BaseAsset != asset || sym.QuoteAsset != q {
			continue
		}
		quoteRate, _, ok := m.graph.QuoteRate(q)
		if !ok {
			continue
		}
		trades, err := s.ex.SpotTrades(ctx, binance.TradeQuery{Symbol: symbol, Limit: binanceTradePage})
		if err != nil {
			return nil, nil, false, false, fmt.Errorf("%s trades: %w", symbol, err)
		}
		pairs = append(pairs, symbol)
		oldest := int64(0)
		for _, tr := range trades {
			msTime, err := strconv.ParseInt(strings.TrimSpace(string(tr.Time)), 10, 64)
			if err != nil {
				continue
			}
			if oldest == 0 || msTime < oldest {
				oldest = msTime
			}
			at := time.UnixMilli(msTime).UTC()
			if !at.After(since) {
				continue
			}
			qty, value, fee := decimal(tr.Qty), decimal(tr.QuoteQty), decimal(tr.Commission)
			if qty == nil || qty.Sign() <= 0 {
				continue
			}
			if value == nil || value.Sign() == 0 {
				if p := decimal(tr.Price); p != nil {
					value = new(big.Rat).Mul(p, qty)
				}
			}
			if value == nil {
				continue
			}
			f := buckets.Fill{Time: at, Order: symbol + "#" + string(tr.OrderID), Buy: isTrue(tr.IsBuyer), Qty: qty,
				Value: new(big.Rat).Mul(value, quoteRate)}
			if fee != nil && fee.Sign() > 0 {
				switch tr.CommissionAsset {
				case asset:
					f.BaseFee = fee
				case q:
					f.FeeUSDT = new(big.Rat).Mul(fee, quoteRate)
				default:
					otherFees = true
					if r, _, ok := m.graph.QuoteRate(tr.CommissionAsset); ok {
						f.FeeUSDT = new(big.Rat).Mul(fee, r)
					}
				}
			}
			fills = append(fills, f)
		}
		if len(trades) >= binanceTradePage && oldest > since.UnixMilli() {
			incomplete = true
		}
	}
	return fills, pairs, incomplete, otherFees, nil
}
