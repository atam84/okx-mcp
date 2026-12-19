package simulation

import (
	"cmp"
	"fmt"
	"math/big"
	"slices"
	"strings"
)

// Batch is shared by the in-memory MCP tool and the local paper journal.
// The first batch defines immutable initial balances and instrument rules.
type Batch struct {
	Risk    *RiskLimits  `json:"risk,omitempty" jsonschema:"supply an empty object for experimental risk limits. Omit for legacy unrestricted replay"`
	Initial []Allocation `json:"initial,omitempty" jsonschema:"initial fictional balances and starting USDT valuation prices, required for a new simulation"`
	Markets []Market     `json:"markets,omitempty" jsonschema:"one set of Spot USDT filters per simulated base asset"`
	Events  []Action     `json:"events,omitempty" jsonschema:"chronological events, identical IDs replay once"`
}

type Market struct {
	Group    string `json:"group,omitempty" jsonschema:"correlated assets share a single cycle slot, defaults to asset"`
	Asset    string `json:"asset"`
	TickSize string `json:"tick_size"`
	LotSize  string `json:"lot_size"`
	MinSize  string `json:"min_size" jsonschema:"minimum order size in base units after rounding"`
	MaxSize  string `json:"max_size,omitempty"`
}

type Action struct {
	Note      string `json:"note,omitempty" jsonschema:"explanation for a risk halt or documented resume"`
	ID        string `json:"id" jsonschema:"unique event ID, also order ID for buy, sell or close"`
	AtMS      int64  `json:"at_ms" jsonschema:"nondecreasing simulated time in milliseconds"`
	Kind      string `json:"kind" jsonschema:"buy, sell, close, cancel, bid, ask, tick, deposit, withdraw, mark, halt, feed_lost, unknown_order, reconcile or resume"`
	Asset     string `json:"asset,omitempty" jsonschema:"base symbol for entry orders and liquidity, currency for external flows"`
	OrderID   string `json:"order_id,omitempty" jsonschema:"entry ID for close, target order ID for cancel"`
	Price     string `json:"price,omitempty" jsonschema:"valuation for mark, limit price for orders or exact price for a bid or ask"`
	Quantity  string `json:"quantity,omitempty" jsonschema:"base units for entry orders or fresh liquidity, currency units for flows, omitted for close"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
	TTLMS     int64  `json:"ttl_ms,omitempty" jsonschema:"required order lifetime from submission, exclusive end, maximum one day"`
	FeeBps    string `json:"fee_bps,omitempty" jsonschema:"commission in basis points on fills, default zero"`
	FeeAsset  string `json:"fee_asset,omitempty" jsonschema:"default received currency, or a funded third token with a valuation price"`
}

type BrokerReport struct {
	Risk       *RiskReport `json:"risk,omitempty"`
	AtMS       int64       `json:"at_ms"`
	EventCount int         `json:"event_count"`
	Portfolio  Report      `json:"portfolio"`
	Orders     []Order     `json:"orders"`
	Fills      []Fill      `json:"fills"`
}

type Order struct {
	ID        string `json:"id"`
	CycleID   string `json:"cycle_id"`
	Asset     string `json:"asset"`
	Side      string `json:"side"`
	Limit     string `json:"limit"`
	Quantity  string `json:"quantity"`
	Remaining string `json:"remaining"`
	ReadyMS   int64  `json:"ready_ms"`
	ExpiresMS int64  `json:"expires_ms"`
	Status    string `json:"status"`
}

type Fill struct {
	EventID  string `json:"event_id"`
	OrderID  string `json:"order_id"`
	AtMS     int64  `json:"at_ms"`
	Price    string `json:"price"`
	Quantity string `json:"quantity"`
	Spent    string `json:"spent"`
	Received string `json:"received" jsonschema:"net amount after any fee in the received currency"`
	FeeAsset string `json:"fee_asset"`
	Fee      string `json:"fee"`
}

type filters struct{ tick, lot, min, max *big.Rat }
type pending struct {
	Order
	limit, left, feeRate, original *big.Rat
	feeAsset                       string
	exit                           bool
}
type broker struct {
	risk   *riskState
	book   *ledger
	rules  map[string]filters
	orders []*pending
	active map[string]*pending // at most one live order per cycle
	fills  []Fill
	now    int64
	seen   map[string]Action
}

func newBroker(initial []Allocation, markets []Market, limits *RiskLimits) (*broker, error) {
	if len(initial) == 0 || len(initial) > 100 || len(markets) == 0 || len(markets) > 100 {
		return nil, fmt.Errorf("supply 1 to 100 initial allocations and markets")
	}
	l, err := newLedger(initial)
	if err != nil {
		return nil, err
	}
	b := &broker{book: l, rules: map[string]filters{}, active: map[string]*pending{}, seen: map[string]Action{}, fills: []Fill{}}
	for i, m := range markets {
		asset := strings.ToUpper(strings.TrimSpace(m.Asset))
		tick, te := number(m.TickSize, false)
		lot, le := number(m.LotSize, false)
		minimum, me := number(m.MinSize, false)
		maximum, xe := number(m.MaxSize, true)
		if asset == quote || l.holdings[asset] == nil || b.rules[asset].lot != nil ||
			te != nil || le != nil || me != nil || xe != nil || (m.MaxSize != "" && maximum.Cmp(minimum) < 0) {
			return nil, fmt.Errorf("markets[%d]: expected a unique declared base asset and valid positive tick_size, lot_size, min_size and optional max_size", i)
		}
		b.rules[asset] = filters{tick, lot, minimum, maximum}
	}
	if limits != nil {
		b.risk, err = newRiskState(*limits, markets, l)
		if err != nil {
			return nil, err
		}
	}
	return b, nil
}

// Orders round conservatively. Never round a buy above its limit or a sell below it.
func multiple(x, step *big.Rat, up bool) *big.Rat {
	q := new(big.Rat).Quo(x, step)
	n := new(big.Int).Quo(q.Num(), q.Denom())
	if up && !q.IsInt() {
		n.Add(n, big.NewInt(1))
	}
	return new(big.Rat).Mul(new(big.Rat).SetInt(n), step)
}

func cost(side string, quantity, price *big.Rat) *big.Rat {
	if side == "buy" {
		return new(big.Rat).Mul(quantity, price)
	}
	return new(big.Rat).Set(quantity)
}

func (b *broker) submit(a Action) error {
	if a.LatencyMS < 0 || a.TTLMS <= a.LatencyMS || a.TTLMS > 86400000 {
		return fmt.Errorf("require 0 <= latency_ms < ttl_ms <= 86400000")
	}
	id, asset, side := a.ID, a.Asset, a.Kind
	exit := a.Kind == "close"
	var size *big.Rat
	if exit {
		c := b.book.cycles[a.OrderID]
		if a.Asset != "" || a.Quantity != "" || c == nil || c.closed || b.active[a.OrderID] != nil {
			return fmt.Errorf("close requires order_id of an inactive entry with a reserve, omit asset and quantity")
		}
		id, asset, side = c.id, c.base, "buy"
		if c.heldAsset == asset {
			side = "sell"
		}
		size = new(big.Rat).Set(c.held)
	} else {
		var err error
		size, err = number(a.Quantity, false)
		if err != nil || a.OrderID != "" {
			return fmt.Errorf("entry requires positive quantity and no order_id")
		}
	}
	r, ok := b.rules[asset]
	price, err := number(a.Price, false)
	if !ok || err != nil {
		return fmt.Errorf("order requires a declared market and positive price")
	}
	price = multiple(price, r.tick, side == "sell")
	if price.Sign() == 0 {
		return fmt.Errorf("price below tick_size")
	}
	if exit && side == "buy" {
		size.Quo(size, price)
	}
	size = multiple(size, r.lot, false)
	if size.Cmp(r.min) < 0 || size.Sign() == 0 || (r.max.Sign() > 0 && size.Cmp(r.max) > 0) {
		return fmt.Errorf("rounded quantity outside market limits")
	}
	spend, receive := asset, quote
	if side == "buy" {
		spend, receive = quote, asset
	}
	fee, err := number(a.FeeBps, true)
	feeAsset := strings.ToUpper(strings.TrimSpace(a.FeeAsset))
	if feeAsset == "" {
		feeAsset = receive
	}
	if err != nil || fee.Cmp(big.NewRat(10000, 1)) >= 0 || feeAsset == spend || b.book.holdings[feeAsset] == nil {
		return fmt.Errorf("require 0 <= fee_bps < 10000 and fee_asset received or a declared third currency")
	}
	if !exit {
		if b.risk != nil && !b.risk.admit(b, a, size, price) {
			return nil
		}
		h := b.book.holdings[spend]
		lock := cost(side, size, price)
		if lock.Cmp(h.available) > 0 {
			return fmt.Errorf("insufficient available %s", spend)
		}
		h.available.Sub(h.available, lock)
		h.locked.Add(&h.locked, lock)
	}
	o := &pending{Order: Order{ID: a.ID, CycleID: id, Asset: asset, Side: side, Limit: decimal(price), Quantity: decimal(size),
		ReadyMS: b.now + a.LatencyMS, ExpiresMS: b.now + a.TTLMS, Status: "open"},
		limit: price, left: size, original: new(big.Rat).Set(size), feeRate: fee.Quo(fee, big.NewRat(10000, 1)), feeAsset: feeAsset, exit: exit}
	b.orders = append(b.orders, o)
	b.active[id] = o
	return nil
}

func (b *broker) finish(o *pending, status string) {
	delete(b.active, o.CycleID)
	o.Status = status
	if !o.exit {
		asset := o.Asset
		if o.Side == "buy" {
			asset = quote
		}
		h := b.book.holdings[asset]
		refund := cost(o.Side, o.left, o.limit)
		h.locked.Sub(&h.locked, refund)
		h.available.Add(h.available, refund)
	} else if status == "filled" {
		c := b.book.cycles[o.CycleID]
		// Rounding or a better repurchase price can leave change. Keep it
		// visible and isolated, never reuse it as working capital.
		h := b.book.holdings[c.heldAsset]
		h.residual.Add(&h.residual, c.held)
		if b.risk != nil {
			b.risk.settle(b, c)
		}
		b.book.settle(c, &c.recovered)
	}
}

func (b *broker) fill(o *pending, eventID string, qty, price *big.Rat) error {
	spent, received := o.Asset, quote
	if o.Side == "buy" {
		spent, received = quote, o.Asset
	}
	debit := cost(o.Side, qty, price)
	credit := new(big.Rat).Set(qty)
	if o.Side == "sell" {
		credit.Mul(credit, price)
	}
	fee := new(big.Rat).Mul(credit, o.feeRate)
	if o.feeAsset != received {
		// Third-token commissions use the fill notional and the token's
		// configured USDT price, never the base asset's final valuation.
		fee.Mul(qty, price).Mul(fee, o.feeRate)
		fee.Quo(fee, b.book.holdings[o.feeAsset].price)
	}
	// Round each commission up to 18 fractional digits in the charged currency.
	fee = multiple(fee, big.NewRat(1, 1_000_000_000_000_000_000), true)
	if o.feeAsset == received {
		credit.Sub(credit, fee)
		if credit.Sign() <= 0 {
			return fmt.Errorf("rounded fee consumes the entire receipt")
		}
	} else {
		free := b.book.holdings[o.feeAsset].available
		if free.Cmp(fee) < 0 {
			return fmt.Errorf("insufficient available %s for commission", o.feeAsset)
		}
		free.Sub(free, fee)
		if b.risk != nil {
			b.risk.charge(o.CycleID, fee, b.book.holdings[o.feeAsset].price)
		}
	}
	c := b.book.cycles[o.CycleID]
	if !o.exit {
		if c == nil {
			c = &cycle{id: o.ID, base: o.Asset, spentAsset: spent, heldAsset: received, principal: new(big.Rat), held: new(big.Rat)}
			b.book.cycles[c.id] = c
			b.book.opened = append(b.book.opened, c)
		}
		h := b.book.holdings[spent]
		lock := cost(o.Side, qty, o.limit)
		h.locked.Sub(&h.locked, lock)
		h.available.Add(h.available, lock.Sub(lock, debit))
		c.principal.Add(c.principal, debit)
		c.held.Add(c.held, credit)
	} else {
		c.held.Sub(c.held, debit)
		c.recovered.Add(&c.recovered, credit)
	}
	b.fills = append(b.fills, Fill{EventID: eventID, OrderID: o.ID, AtMS: b.now, Price: decimal(price), Quantity: decimal(qty),
		Spent: decimal(debit), Received: decimal(credit), FeeAsset: o.feeAsset, Fee: decimal(fee)})
	o.left.Sub(o.left, qty)
	o.Status = "partial"
	if o.left.Sign() == 0 {
		b.finish(o, "filled")
	}
	return nil
}

// A liquidity event is fresh executable quantity at one price. It is
// shared in price/time order and never carried to a later event.
func (b *broker) match(a Action) error {
	r, ok := b.rules[a.Asset]
	price, pe := number(a.Price, false)
	qty, qe := number(a.Quantity, false)
	if !ok || pe != nil || qe != nil || !new(big.Rat).Quo(price, r.tick).IsInt() {
		return fmt.Errorf("bid/ask requires a declared asset, positive quantity and tick-aligned price")
	}
	qty = multiple(qty, r.lot, false)
	var candidates []*pending
	for _, o := range b.orders {
		if b.active[o.CycleID] != o || o.Asset != a.Asset || o.ReadyMS > b.now {
			continue
		}
		if (a.Kind == "ask" && o.Side == "buy" && price.Cmp(o.limit) <= 0) ||
			(a.Kind == "bid" && o.Side == "sell" && price.Cmp(o.limit) >= 0) {
			candidates = append(candidates, o)
		}
	}
	slices.SortStableFunc(candidates, func(x, y *pending) int {
		c := x.limit.Cmp(y.limit)
		if x.Side == "buy" {
			c = -c
		}
		if c == 0 {
			return cmp.Compare(x.ReadyMS, y.ReadyMS)
		}
		return c
	})
	for _, o := range candidates {
		if qty.Sign() == 0 {
			break
		}
		if b.active[o.CycleID] != o {
			continue
		}
		if b.risk != nil && !o.exit && !b.risk.checkPending(b, o, a.ID, price) {
			continue
		}
		part := new(big.Rat).Set(qty)
		if part.Cmp(o.left) > 0 {
			part.Set(o.left)
		}
		if err := b.fill(o, a.ID, part, price); err != nil {
			return err
		}
		qty.Sub(qty, part)
		if b.risk != nil {
			b.risk.update(b, a.ID, false)
		}
	}
	return nil
}

func (b *broker) apply(a Action) error {
	if !identifier.MatchString(a.ID) || a.AtMS < b.now || a.AtMS > 253402300799999 {
		return fmt.Errorf("invalid id or out-of-order at_ms")
	}
	if b.risk != nil && a.AtMS/dayMS != b.now/dayMS {
		b.risk.startDay()
	}
	b.now = a.AtMS
	for _, o := range b.active {
		if o.ExpiresMS <= b.now {
			b.finish(o, "expired")
		}
	}
	a.Asset = strings.ToUpper(strings.TrimSpace(a.Asset))
	if a.Note != "" && a.Kind != "halt" && a.Kind != "resume" && a.Kind != "feed_lost" && a.Kind != "unknown_order" {
		return fmt.Errorf("unexpected note")
	}
	switch a.Kind {
	case "buy", "sell", "close":
		return b.submit(a)
	}
	if a.FeeBps != "" || a.FeeAsset != "" || a.TTLMS != 0 || a.LatencyMS != 0 {
		return fmt.Errorf("fees and timing parameters apply only to orders")
	}
	if a.Kind == "cancel" || a.Kind == "tick" {
		if a.Asset != "" || a.Price != "" || a.Quantity != "" {
			return fmt.Errorf("unexpected asset, price or quantity")
		}
		if a.Kind == "cancel" {
			for _, o := range b.active {
				if o.ID == a.OrderID {
					b.finish(o, "cancelled")
					return nil
				}
			}
			return fmt.Errorf("order_id must identify a live order")
		}
		if a.OrderID != "" {
			return fmt.Errorf("tick cannot target an order")
		}
		return nil
	}
	if a.OrderID != "" {
		return fmt.Errorf("unexpected order_id")
	}
	switch a.Kind {
	case "mark", "halt", "resume", "feed_lost", "unknown_order", "reconcile":
		if b.risk == nil {
			return fmt.Errorf("risk events require risk configuration in the first batch")
		}
		return b.risk.control(b, a)
	case "ask", "bid":
		return b.match(a)
	case "deposit", "withdraw":
		if a.Price != "" {
			return fmt.Errorf("external flows cannot have a price")
		}
		return b.book.apply(Event{Kind: a.Kind, Asset: a.Asset, Amount: a.Quantity})
	default:
		return fmt.Errorf("unknown event kind")
	}
}

func (b *broker) appendEvents(events []Action) ([]Action, error) {
	var fresh []Action
	for i, a := range events {
		if prev, ok := b.seen[a.ID]; ok {
			if a != prev {
				return nil, fmt.Errorf("events[%d]: conflicting duplicate id %q", i, a.ID)
			}
			continue
		}
		if err := b.apply(a); err != nil {
			return nil, fmt.Errorf("events[%d]: %w", i, err)
		}
		if b.risk != nil {
			b.risk.update(b, a.ID, a.Kind == "deposit" || a.Kind == "withdraw")
		}
		b.seen[a.ID] = a
		fresh = append(fresh, a)
	}
	return fresh, nil
}

func (b *broker) report() BrokerReport {
	out := BrokerReport{AtMS: b.now, EventCount: len(b.seen), Portfolio: b.book.report(), Orders: []Order{}, Fills: b.fills}
	for _, o := range b.orders {
		row := o.Order
		row.Remaining = decimal(o.left)
		if row.Status == "open" && b.now < row.ReadyMS {
			row.Status = "pending"
		}
		out.Orders = append(out.Orders, row)
	}
	if b.risk != nil {
		out.Risk = b.risk.report(b)
	}
	return out
}

func ReplayOrders(in Batch) (BrokerReport, error) {
	if len(in.Events) > 1000 {
		return BrokerReport{}, fmt.Errorf("at most 1000 events per batch")
	}
	b, err := newBroker(in.Initial, in.Markets, in.Risk)
	if err != nil {
		return BrokerReport{}, err
	}
	if _, err = b.appendEvents(in.Events); err != nil {
		return BrokerReport{}, err
	}
	return b.report(), nil
}
