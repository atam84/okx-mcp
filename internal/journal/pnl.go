package journal

import (
	"fmt"
	"math/big"
	"sort"
	"strings"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

// PnLOptions selects the results. From and To bound, in milliseconds, the
// time a gain is realized (the closing fill); zero is open.
type PnLOptions struct {
	From     int64
	To       int64
	Strategy string
	Detail   bool
}

// Holding is a quantity bought and not yet sold, at its average cost.
type Holding struct {
	Instrument   string `json:"instrument"`
	Quantity     string `json:"quantity"`
	Cost         string `json:"cost" jsonschema:"in the quote currency, fees included"`
	AveragePrice string `json:"average_price"`
}

// OpenSale is a quantity sold first and not yet bought back.
type OpenSale struct {
	Instrument   string `json:"instrument"`
	SaleOrderID  string `json:"sale_order_id,omitempty"`
	SoldQuantity string `json:"sold_quantity"`
	NetProceeds  string `json:"net_proceeds" jsonschema:"in the quote currency, after the sale's fee"`
	BoughtBack   string `json:"bought_back,omitempty" jsonschema:"quantity bought back so far by the linked buys"`
	Linked       bool   `json:"linked" jsonschema:"true when a buy names this sale in closes; false for a sale beyond the strategy's inventory that no buy closes yet"`
}

// Exposure is what a strategy still has open.
type Exposure struct {
	Inventory       []Holding  `json:"inventory,omitempty"`
	AwaitingBuyBack []OpenSale `json:"awaiting_buy_back,omitempty"`
	OpenOrders      int        `json:"open_orders"`
	OpenBuyValue    string     `json:"open_buy_value_usdt,omitempty" jsonschema:"unfilled part of open Spot limit buys"`
}

// Trip is one sell-first round trip: a sale and the buys that close it.
type Trip struct {
	Instrument     string   `json:"instrument"`
	SaleOrderID    string   `json:"sale_order_id"`
	BuyOrderIDs    []string `json:"buy_order_ids"`
	SoldQuantity   string   `json:"sold_quantity"`
	NetProceeds    string   `json:"net_proceeds"`
	BoughtQuantity string   `json:"bought_quantity"`
	Received       string   `json:"received" jsonschema:"bought quantity after the coin fee"`
	Spent          string   `json:"spent"`
	CoinsGained    string   `json:"coins_gained"`
	Realized       string   `json:"realized" jsonschema:"coins gained at the buy-back price plus the quote left over"`
	ClosedMS       int64    `json:"closed_ms"`
}

// StrategyResult sums one strategy, named by its tag prefix.
type StrategyResult struct {
	Strategy     string            `json:"strategy"`
	RealizedUSDT string            `json:"realized_usdt" jsonschema:"net of fees: sell-first trips closed in the period, average-cost Spot sales and swap closing P&L"`
	FeesUSDT     string            `json:"fees_usdt" jsonschema:"fees paid on the period's fills, coin fees valued at the fill price"`
	CoinsGained  map[string]string `json:"coins_gained,omitempty" jsonschema:"coins gained by sell-first trips closed in the period"`
	RoundTrips   int               `json:"round_trips"`
	OrdersFilled int               `json:"orders_filled"`
	Fills        int               `json:"fills"`
	OtherQuotes  map[string]string `json:"realized_other_quotes,omitempty" jsonschema:"realized on pairs not quoted in USDT, by quote currency"`
	Open         Exposure          `json:"open"`
	Trips        []Trip            `json:"trips,omitempty"`
	Notes        []string          `json:"notes,omitempty"`
}

type fillTag struct {
	tag, closes string
}

type sale struct {
	instrument, orderID, strategy string
	qty, net, feeBase             *big.Rat
	buys                          map[string]bool
	backQty, notional, feeQuote   *big.Rat
	backFee                       *big.Rat
	closed                        int64
	hasSale                       bool
}

type book struct {
	qty, cost, unmatchedQty, unmatchedNet *big.Rat
}

type acc struct {
	r          StrategyResult
	realized   *big.Rat
	fees       *big.Rat
	other      map[string]*big.Rat
	coins      map[string]*big.Rat
	openBuy    *big.Rat
	books      map[string]*book
	orders     map[string]bool
	closingOrd map[string]bool
	missing    int
}

func rat(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(strings.TrimSpace(s))
	if !ok {
		return new(big.Rat)
	}
	return r
}

func fmtRat(r *big.Rat) string { return portfolio.FormatDecimal(r, 8) }

func pair(instrument string) (base, quote string) {
	parts := strings.Split(instrument, "-")
	if len(parts) < 2 {
		return instrument, ""
	}
	return parts[0], parts[1]
}

func within(ts int64, o PnLOptions) bool {
	return ts >= o.From && (o.To == 0 || ts < o.To)
}

// dust is the value under which an average-cost position counts as closed.
var dust = big.NewRat(1, 100)

// StrategyPnL computes the results by strategy from the journal. Sell-first
// trips follow okx-trading's tiers.py: the coins gained (bought back after
// the coin fee, less sold) valued at the buy-back price, plus the quote left
// from the sale's net proceeds. Other Spot fills use the average cost, fees
// included; swaps use OKX's closing P&L plus fees.
func StrategyPnL(entries []Entry, fills []datastore.JournalFill, labels map[string]datastore.Label, o PnLOptions) []StrategyResult {
	byOrder := map[string]Entry{}
	for _, e := range entries {
		if e.Kind == "order" && e.OrderID != "" {
			byOrder[e.OrderID] = e
		}
	}
	tagOf := func(f datastore.JournalFill) fillTag {
		if e, ok := byOrder[f.OrderID]; ok {
			return fillTag{e.EffectiveTag, e.ClosesSale}
		}
		t := fillTag{tag: f.OKXTag}
		if l, ok := labels[f.OrderID]; ok {
			if l.Tag != "" {
				t.tag = l.Tag
			}
			t.closes = l.Closes
		}
		return t
	}
	accs := map[string]*acc{}
	get := func(strategy string) *acc {
		a, ok := accs[strategy]
		if !ok {
			a = &acc{r: StrategyResult{Strategy: strategy}, realized: new(big.Rat), fees: new(big.Rat), other: map[string]*big.Rat{},
				coins: map[string]*big.Rat{}, openBuy: new(big.Rat), books: map[string]*book{}, orders: map[string]bool{}, closingOrd: map[string]bool{}}
			accs[strategy] = a
		}
		return a
	}
	addRealized := func(a *acc, quote string, v *big.Rat) {
		if quote == "USDT" {
			a.realized.Add(a.realized, v)
			return
		}
		if a.other[quote] == nil {
			a.other[quote] = new(big.Rat)
		}
		a.other[quote].Add(a.other[quote], v)
	}

	// Sales closed by a linked buy, and the strategy each belongs to: the
	// sale's, else the first tagged buy's.
	tags := make([]fillTag, len(fills))
	sales := map[string]*sale{}
	link := func(saleID, buyID, instrument string) {
		s := sales[saleID]
		if s == nil {
			s = &sale{orderID: saleID, instrument: instrument, qty: new(big.Rat), net: new(big.Rat), feeBase: new(big.Rat),
				buys: map[string]bool{}, backQty: new(big.Rat), notional: new(big.Rat), feeQuote: new(big.Rat), backFee: new(big.Rat)}
			sales[saleID] = s
		}
		if buyID != "" {
			s.buys[buyID] = true
		}
	}
	for i, f := range fills {
		tags[i] = tagOf(f)
		if f.InstType == okx.InstSpot && f.Side == "buy" && tags[i].closes != "" {
			link(tags[i].closes, f.OrderID, f.Instrument)
		}
	}
	for _, e := range entries {
		if e.Side == "buy" && e.ClosesSale != "" && e.InstType != okx.InstSwap {
			link(e.ClosesSale, e.OrderID, e.Instrument)
		}
	}
	for id, l := range labels {
		if l.Closes != "" {
			if e, ok := byOrder[id]; !ok || e.Side == "buy" {
				link(l.Closes, id, e.Instrument)
			}
		}
	}
	buyTag := map[string]string{}
	for i, f := range fills {
		if s := sales[f.OrderID]; s != nil && f.Side == "sell" {
			s.instrument = f.Instrument
			if tags[i].tag != "" {
				s.strategy = Strategy(tags[i].tag)
			}
		}
		if f.Side == "buy" && tags[i].closes != "" && tags[i].tag != "" && buyTag[tags[i].closes] == "" {
			buyTag[tags[i].closes] = Strategy(tags[i].tag)
		}
	}
	for _, e := range entries {
		if e.ClosesSale != "" && e.EffectiveTag != "" && buyTag[e.ClosesSale] == "" {
			buyTag[e.ClosesSale] = e.Strategy
		}
	}
	for id, s := range sales {
		if s.strategy == "" {
			s.strategy = buyTag[id]
		}
		if s.strategy == "" {
			s.strategy = Untagged
		}
	}

	for i, f := range fills {
		base, quote := pair(f.Instrument)
		strategy := Strategy(tags[i].tag)
		closing := sales[tags[i].closes]
		if f.Side != "buy" || f.InstType != okx.InstSpot {
			closing = nil
		}
		if s := sales[f.OrderID]; s != nil && f.Side == "sell" {
			strategy = s.strategy
		} else if closing != nil {
			strategy = closing.strategy
		}
		a := get(strategy)
		px, sz, fee := rat(f.Price), rat(f.Size), new(big.Rat).Neg(rat(f.Fee)) // fee > 0 when paid
		feeQuote, feeBase := new(big.Rat), new(big.Rat)
		switch f.FeeCcy {
		case quote:
			feeQuote = fee
		case base:
			feeBase = fee
		}
		if within(f.TsMS, o) {
			a.r.Fills++
			a.orders[f.OrderID] = true
			if quote == "USDT" {
				a.fees.Add(a.fees, new(big.Rat).Add(feeQuote, new(big.Rat).Mul(feeBase, px)))
			}
		}
		if f.InstType != okx.InstSpot {
			if within(f.TsMS, o) {
				pnl := rat(f.PnL)
				addRealized(a, quote, new(big.Rat).Sub(pnl, fee))
				if pnl.Sign() != 0 {
					a.closingOrd[f.OrderID] = true
				}
			}
			continue
		}
		notional := new(big.Rat).Mul(sz, px)
		if s := sales[f.OrderID]; s != nil && f.Side == "sell" {
			s.hasSale = true
			s.qty.Add(s.qty, sz)
			s.feeBase.Add(s.feeBase, feeBase)
			s.net.Add(s.net, new(big.Rat).Sub(notional, feeQuote))
			continue
		}
		if closing != nil && f.Side == "buy" {
			closing.backQty.Add(closing.backQty, sz)
			closing.notional.Add(closing.notional, notional)
			closing.feeQuote.Add(closing.feeQuote, feeQuote)
			closing.backFee.Add(closing.backFee, feeBase)
			if f.TsMS > closing.closed {
				closing.closed = f.TsMS
			}
			continue
		}
		b := a.books[f.Instrument]
		if b == nil {
			b = &book{qty: new(big.Rat), cost: new(big.Rat), unmatchedQty: new(big.Rat), unmatchedNet: new(big.Rat)}
			a.books[f.Instrument] = b
		}
		if f.Side == "buy" {
			b.qty.Add(b.qty, new(big.Rat).Sub(sz, feeBase))
			b.cost.Add(b.cost, new(big.Rat).Add(notional, feeQuote))
			continue
		}
		out := new(big.Rat).Add(sz, feeBase)
		proceeds := new(big.Rat).Sub(notional, feeQuote)
		matched := new(big.Rat).Set(out)
		if b.qty.Cmp(matched) < 0 {
			matched.Set(b.qty)
		}
		if matched.Sign() <= 0 {
			b.unmatchedQty.Add(b.unmatchedQty, out)
			b.unmatchedNet.Add(b.unmatchedNet, proceeds)
			continue
		}
		share := new(big.Rat).Quo(matched, out)
		avg := new(big.Rat).Quo(b.cost, b.qty)
		basis := new(big.Rat).Mul(avg, matched)
		gain := new(big.Rat).Sub(new(big.Rat).Mul(proceeds, share), basis)
		b.qty.Sub(b.qty, matched)
		b.cost.Sub(b.cost, basis)
		if rest := new(big.Rat).Sub(out, matched); rest.Sign() > 0 {
			b.unmatchedQty.Add(b.unmatchedQty, rest)
			b.unmatchedNet.Add(b.unmatchedNet, new(big.Rat).Mul(proceeds, new(big.Rat).Sub(big.NewRat(1, 1), share)))
		}
		if within(f.TsMS, o) {
			addRealized(a, quote, gain)
			if new(big.Rat).Mul(b.qty, avg).Cmp(dust) < 0 {
				a.r.RoundTrips++
			}
		}
	}

	// Sell-first trips. A trip closes once the buys received at least the
	// quantity sold, or when none of its closing orders is still open.
	open := map[string]bool{}
	for _, e := range entries {
		if e.ClosesSale != "" && IsOpen(e.State) {
			open[e.ClosesSale] = true
		}
	}
	ids := make([]string, 0, len(sales))
	for id := range sales {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		s := sales[id]
		a := get(s.strategy)
		base, quote := pair(s.instrument)
		if !s.hasSale {
			if s.backQty.Sign() > 0 {
				a.missing++
			}
			continue // the sale predates the journal: its trip cannot be valued
		}
		received := new(big.Rat).Sub(s.backQty, s.backFee)
		sold := new(big.Rat).Add(s.qty, s.feeBase)
		if s.backQty.Sign() == 0 || open[id] && received.Cmp(sold) < 0 {
			a.r.Open.AwaitingBuyBack = append(a.r.Open.AwaitingBuyBack, OpenSale{Instrument: s.instrument, SaleOrderID: id,
				SoldQuantity: fmtRat(s.qty), NetProceeds: fmtRat(s.net), BoughtBack: fmtRat(s.backQty), Linked: true})
			continue
		}
		if !within(s.closed, o) {
			continue
		}
		gained := new(big.Rat).Sub(received, sold)
		backPx := new(big.Rat).Quo(s.notional, s.backQty)
		spent := new(big.Rat).Add(s.notional, s.feeQuote)
		left := new(big.Rat).Sub(s.net, spent)
		realized := new(big.Rat).Add(new(big.Rat).Mul(gained, backPx), left)
		addRealized(a, quote, realized)
		if a.coins[base] == nil {
			a.coins[base] = new(big.Rat)
		}
		a.coins[base].Add(a.coins[base], gained)
		a.r.RoundTrips++
		if o.Detail {
			buys := make([]string, 0, len(s.buys))
			for b := range s.buys {
				buys = append(buys, b)
			}
			sort.Strings(buys)
			a.r.Trips = append(a.r.Trips, Trip{Instrument: s.instrument, SaleOrderID: id, BuyOrderIDs: buys, SoldQuantity: fmtRat(s.qty),
				NetProceeds: fmtRat(s.net), BoughtQuantity: fmtRat(s.backQty), Received: fmtRat(received), Spent: fmtRat(spent),
				CoinsGained: fmtRat(gained), Realized: fmtRat(realized), ClosedMS: s.closed})
		}
	}

	// Open orders.
	for _, e := range entries {
		if !IsOpen(e.State) {
			continue
		}
		a := get(e.Strategy)
		a.r.Open.OpenOrders++
		if e.Kind == "order" && e.InstType == okx.InstSpot && e.Side == "buy" && e.SizeUnit == "base" {
			if _, quote := pair(e.Instrument); quote == "USDT" {
				rest := new(big.Rat).Sub(rat(e.Size), rat(e.Filled))
				if rest.Sign() > 0 {
					a.openBuy.Add(a.openBuy, rest.Mul(rest, rat(e.Price)))
				}
			}
		}
	}

	out := make([]StrategyResult, 0, len(accs))
	for name, a := range accs {
		if o.Strategy != "" && !strings.EqualFold(name, o.Strategy) {
			continue
		}
		instruments := make([]string, 0, len(a.books))
		for inst := range a.books {
			instruments = append(instruments, inst)
		}
		sort.Strings(instruments)
		for _, inst := range instruments {
			b := a.books[inst]
			if b.qty.Sign() > 0 && b.cost.Sign() > 0 {
				a.r.Open.Inventory = append(a.r.Open.Inventory, Holding{Instrument: inst, Quantity: fmtRat(b.qty), Cost: fmtRat(b.cost),
					AveragePrice: fmtRat(new(big.Rat).Quo(b.cost, b.qty))})
			}
			if b.unmatchedQty.Sign() > 0 {
				a.r.Open.AwaitingBuyBack = append(a.r.Open.AwaitingBuyBack, OpenSale{Instrument: inst, SoldQuantity: fmtRat(b.unmatchedQty),
					NetProceeds: fmtRat(b.unmatchedNet)})
			}
		}
		a.r.RealizedUSDT, a.r.FeesUSDT = fmtRat(a.realized), fmtRat(a.fees)
		a.r.RoundTrips += len(a.closingOrd)
		a.r.OrdersFilled = len(a.orders)
		if a.openBuy.Sign() > 0 {
			a.r.Open.OpenBuyValue = portfolio.FormatDecimal(a.openBuy, 2)
		}
		if len(a.coins) > 0 {
			a.r.CoinsGained = map[string]string{}
			for c, v := range a.coins {
				a.r.CoinsGained[c] = fmtRat(v)
			}
		}
		if len(a.other) > 0 {
			a.r.OtherQuotes = map[string]string{}
			for c, v := range a.other {
				a.r.OtherQuotes[c] = fmtRat(v)
			}
		}
		if a.missing > 0 {
			a.r.Notes = append(a.r.Notes, fmt.Sprintf("%d buy-backs close sales the journal does not hold (older than OKX's 3-month history): those trips are not valued", a.missing))
		}
		for _, h := range a.r.Open.AwaitingBuyBack {
			if !h.Linked {
				a.r.Notes = append(a.r.Notes, "awaiting_buy_back lists sales beyond the strategy's inventory that no buy closes yet: they wait for their buy-back, or a buy-back placed without closes needs a journal label to pair it")
				break
			}
		}
		if a.r.Fills == 0 && a.r.RoundTrips == 0 && a.r.Open.OpenOrders == 0 && len(a.r.Open.Inventory) == 0 && len(a.r.Open.AwaitingBuyBack) == 0 {
			continue
		}
		out = append(out, a.r)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Strategy == Untagged) != (out[j].Strategy == Untagged) {
			return out[j].Strategy == Untagged
		}
		return out[i].Strategy < out[j].Strategy
	})
	return out
}
