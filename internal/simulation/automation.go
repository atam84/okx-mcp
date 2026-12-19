package simulation

import (
	"fmt"
	"io"
	"math/big"
)

// Program always starts with an isolated fictional USDT allocation.
type Program struct {
	Strategy *StrategyRule `json:"strategy,omitempty"`
	Market   Market        `json:"market"`
	Budget   string        `json:"budget_usdt"`
	FeeBps   string        `json:"fee_bps,omitempty"`
	Grid     *Grid         `json:"grid,omitempty"`
	DCA      *Schedule     `json:"dca,omitempty"`
	Quotes   []Quote       `json:"quotes,omitempty"`
}

type Schedule struct {
	StartMS    int64  `json:"start_ms"`
	IntervalMS int64  `json:"interval_ms"`
	Amount     string `json:"amount_usdt"`
}

type Quote struct {
	AtMS    int64  `json:"at_ms"`
	Bid     string `json:"bid"`
	Ask     string `json:"ask"`
	BidSize string `json:"bid_size"`
	AskSize string `json:"ask_size"`
}

type Decision struct {
	Quote  Quote  `json:"quote"`
	Action string `json:"action"`
	Reason string `json:"reason"`
	Level  string `json:"buy_level,omitempty"`
	Cycle  string `json:"cycle,omitempty"`
	Fill   *Fill  `json:"fill,omitempty"`
}

type prices struct{ bid, ask, bidSize, askSize *big.Rat }
type automationRule func(Quote, prices) (Decision, error)
type Automation struct {
	b           *broker
	base, fee   string
	last        Quote
	count       int
	requireExit bool
	step        automationRule
}

func DecodeProgram(r io.Reader) (Program, error) {
	var p Program
	err := decode(r, &p)
	return p, err
}

func NewAutomation(p Program) (*Automation, error) {
	budget, err := number(p.Budget, false)
	fee, fe := number(p.FeeBps, true)
	if err != nil || fe != nil || fee.Cmp(big.NewRat(10000, 1)) >= 0 || !symbol.MatchString(p.Market.Asset) {
		return nil, fmt.Errorf("require uppercase base, positive budget_usdt and 0 <= fee_bps < 10000")
	}
	b, err := newBroker([]Allocation{{Asset: quote, Available: p.Budget}, {Asset: p.Market.Asset, PriceUSDT: "1"}}, []Market{p.Market}, nil)
	if err != nil {
		return nil, err
	}
	a := &Automation{b: b, base: p.Market.Asset, fee: p.FeeBps}
	a.requireExit = p.DCA == nil
	switch {
	case p.DCA != nil && p.Grid == nil && p.Strategy == nil:
		a.step, err = a.dca(*p.DCA, budget)
	case p.Grid != nil && p.DCA == nil && p.Strategy == nil:
		a.step, err = a.grid(*p.Grid, budget)
	case p.Grid == nil && p.DCA == nil && p.Strategy != nil:
		a.step, err = a.strategy(*p.Strategy, budget)
	default:
		return nil, fmt.Errorf("require exactly one rule: dca, grid or strategy")
	}
	if err != nil {
		return nil, err
	}
	return a, nil
}

func (a *Automation) Report() BrokerReport { return a.b.report() }

// Observe consumes a new top of book exactly once. Discard the run on error.
func (a *Automation) Observe(q Quote) (Decision, error) {
	if q.AtMS <= 0 || q.AtMS > 253402300799999 || q.AtMS < a.last.AtMS || a.count >= 10000 {
		return Decision{}, fmt.Errorf("expected up to 10000 chronological positive timestamps")
	}
	if q.AtMS == a.last.AtMS {
		if q != a.last {
			return Decision{}, fmt.Errorf("conflicting quote timestamp")
		}
		return wait(q, "duplicate"), nil
	}
	bid, e1 := number(q.Bid, false)
	ask, e2 := number(q.Ask, false)
	bs, e3 := number(q.BidSize, true)
	as, e4 := number(q.AskSize, true)
	tick := a.b.rules[a.base].tick
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || q.BidSize == "" || q.AskSize == "" || bid.Cmp(ask) >= 0 || !new(big.Rat).Quo(bid, tick).IsInt() || !new(big.Rat).Quo(ask, tick).IsInt() {
		return Decision{}, fmt.Errorf("expected tick-aligned bid < ask and nonnegative sizes")
	}
	a.last = q
	a.count++
	a.b.now = q.AtMS
	a.b.book.holdings[a.base].price.Set(bid)
	return a.step(q, prices{bid, ask, bs, as})
}

func wait(q Quote, reason string) Decision { return Decision{Quote: q, Action: "wait", Reason: reason} }

// One all-or-nothing fill per observation. Use the broker for rounding,
// reservations, commissions and settlement. Never reuse a book snapshot.
func (a *Automation) execute(q Quote, p prices, amount *big.Rat, cycleID, reason string) (Decision, error) {
	rules := a.b.rules[a.base]
	id := fmt.Sprintf("auto%d", a.count)
	o := Action{ID: id, AtMS: q.AtMS, TTLMS: 1, FeeBps: a.fee}
	liquidity := Action{ID: id + "fill", AtMS: q.AtMS, Asset: a.base}
	var size, depth *big.Rat
	side := "buy"
	if cycleID == "" {
		size = multiple(new(big.Rat).Quo(amount, p.ask), rules.lot, false)
		depth = p.askSize
		if a.requireExit && !a.canExit(size) {
			return wait(q, "below_exit_minimum"), nil
		}
		o.Kind, o.Asset, o.Price, o.Quantity = "buy", a.base, q.Ask, decimal(size)
		liquidity.Kind, liquidity.Price, liquidity.Quantity = "ask", q.Ask, q.AskSize
		cycleID = id
	} else {
		size = multiple(a.b.book.cycles[cycleID].held, rules.lot, false)
		depth = p.bidSize
		side = "sell"
		o.Kind, o.OrderID, o.Price = "close", cycleID, q.Bid
		liquidity.Kind, liquidity.Price, liquidity.Quantity = "bid", q.Bid, q.BidSize
	}
	if size.Cmp(rules.min) < 0 || rules.max.Sign() > 0 && size.Cmp(rules.max) > 0 {
		return wait(q, "size_limits"), nil
	}
	if size.Cmp(depth) > 0 {
		return wait(q, "insufficient_depth"), nil
	}
	before := len(a.b.fills)
	if _, err := a.b.appendEvents([]Action{o, liquidity}); err != nil {
		return Decision{}, err
	}
	if len(a.b.fills) != before+1 || len(a.b.active) > 0 {
		return Decision{}, fmt.Errorf("incomplete simulated execution")
	}
	return Decision{Quote: q, Action: side, Reason: reason, Cycle: cycleID, Fill: &a.b.fills[before]}, nil
}

func (a *Automation) dca(d Schedule, budget *big.Rat) (automationRule, error) {
	amount, err := number(d.Amount, false)
	if err != nil || amount.Cmp(budget) > 0 || d.StartMS < 0 || d.StartMS > 253402300799999 || d.IntervalMS <= 0 {
		return nil, fmt.Errorf("require start_ms >= 0, interval_ms > 0 and 0 < amount_usdt <= budget_usdt")
	}
	remaining := new(big.Rat).Set(budget)
	lastSlot := int64(-1)
	return func(q Quote, p prices) (Decision, error) {
		if remaining.Cmp(amount) < 0 {
			return wait(q, "budget_complete"), nil
		}
		if q.AtMS < d.StartMS {
			return wait(q, "before_start"), nil
		}
		slot := (q.AtMS - d.StartMS) / d.IntervalMS
		if slot == lastSlot {
			return wait(q, "already_bought"), nil
		}
		decision, err := a.execute(q, p, amount, "", "scheduled")
		if decision.Fill != nil {
			lastSlot = slot
			remaining.Sub(remaining, amount)
		}
		return decision, err
	}, nil
}
