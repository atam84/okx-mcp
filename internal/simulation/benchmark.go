package simulation

import (
	"fmt"
	"math/big"
	"strings"
	"time"
)

// DCA is an independent, evenly spaced benchmark at the latest known mark.
type DCA struct {
	Asset      string `json:"asset"`
	StartMS    int64  `json:"start_ms"`
	IntervalMS int64  `json:"interval_ms"`
	Count      int    `json:"count"`
	AmountUSDT string `json:"amount_usdt"`
	FeeBps     string `json:"fee_bps,omitempty"`
}

type Day struct {
	Date           string    `json:"date"`
	AtMS           int64     `json:"at_ms"`
	ManagedUSDT    string    `json:"managed_usdt"`
	PassiveUSDT    string    `json:"passive_usdt"`
	DCAUSDT        string    `json:"dca_usdt,omitempty"`
	DifferenceUSDT string    `json:"difference_usdt"`
	ExternalUSDT   string    `json:"external_usdt"`
	FeesUSDT       string    `json:"fees_usdt"`
	SlippageUSDT   string    `json:"slippage_usdt"`
	Refusals       int       `json:"refusals"`
	MaxDrawdownBps string    `json:"max_drawdown_bps"`
	Balances       []Balance `json:"balances"`
}

type comparison struct {
	dca            *ledger
	asset          string
	amount, fee    *big.Rat
	date           string
	at             int64
	peakLoss, flow big.Rat
}

func (c *comparison) init(in Backtest, b *broker, points *[]point) error {
	if in.DCA == nil {
		return nil
	}
	d := *in.DCA
	c.asset = strings.ToUpper(strings.TrimSpace(d.Asset))
	amount, ae := number(d.AmountUSDT, false)
	fee, fe := number(d.FeeBps, true)
	if ae != nil || fe != nil || fee.Cmp(big.NewRat(10000, 1)) >= 0 || b.rules[c.asset].lot == nil ||
		d.StartMS < 0 || d.StartMS > 253402300799999 || d.IntervalMS < 1 || d.IntervalMS > 365*dayMS || d.Count < 1 || d.Count > 10000 {
		return fmt.Errorf("invalid dca asset, budget, fee or schedule")
	}
	budget := new(big.Rat).Mul(amount, big.NewRat(int64(d.Count), 1))
	if budget.Cmp(b.book.holdings[quote].available) > 0 {
		return fmt.Errorf("dca budget exceeds initial free USDT")
	}
	c.amount, c.fee = amount, fee.Quo(fee, big.NewRat(10000, 1))
	var err error
	c.dca, err = newLedger(in.Initial)
	if err != nil {
		return err
	}
	for i := 0; i < d.Count; i++ {
		at := d.StartMS + int64(i)*d.IntervalMS
		*points = append(*points, point{at: at, purchase: true, event: Action{Kind: "tick", AtMS: at, ID: fmt.Sprintf("__dca_%d", i)}})
	}
	return nil
}

func (c *comparison) purchase(r filters) error {
	cash, h := c.dca.holdings[quote].available, c.dca.holdings[c.asset]
	units := multiple(new(big.Rat).Quo(c.amount, h.price), r.lot, false)
	if units.Cmp(r.min) < 0 || r.max.Sign() > 0 && units.Cmp(r.max) > 0 {
		return fmt.Errorf("dca size outside market limits")
	}
	cost := new(big.Rat).Mul(units, h.price)
	if cash.Cmp(cost) < 0 {
		return fmt.Errorf("insufficient dca cash after withdrawals")
	}
	cash.Sub(cash, cost)
	fee := multiple(new(big.Rat).Mul(units, c.fee), precisionStep, true)
	if units.Cmp(fee) <= 0 {
		return fmt.Errorf("dca fee consumes receipt")
	}
	h.available.Add(h.available, units.Sub(units, fee))
	return nil
}

func utcDay(ms int64) string { return time.UnixMilli(ms).UTC().Format(time.DateOnly) }

func (c *comparison) record(s *strategy, pt point) error {
	b := s.b
	a := pt.event
	c.date, c.at = utcDay(b.now), b.now
	switch a.Kind {
	case "deposit", "withdraw":
		asset := strings.ToUpper(strings.TrimSpace(a.Asset))
		value := new(big.Rat).Mul(parsed(a.Quantity), b.book.holdings[asset].price)
		if a.Kind == "withdraw" {
			value.Neg(value)
		}
		c.flow.Add(&c.flow, value)
		if c.dca != nil {
			if err := c.dca.apply(Event{Kind: a.Kind, Asset: asset, Amount: a.Quantity}); err != nil {
				return fmt.Errorf("dca cannot mirror flow: %w", err)
			}
		}
	case "mark":
		if c.dca != nil {
			asset := strings.ToUpper(strings.TrimSpace(a.Asset))
			c.dca.holdings[asset].price = b.book.holdings[asset].price
		}
	}
	if pt.purchase {
		if err := c.purchase(b.rules[c.asset]); err != nil {
			return err
		}
	}
	if loss := b.risk.drawdown(); loss.Cmp(&c.peakLoss) > 0 {
		c.peakLoss.Set(loss)
	}
	return nil
}

func (c *comparison) snapshot(s *strategy) {
	p := s.b.book.report()
	d := Day{Date: c.date, AtMS: c.at, ManagedUSDT: p.ManagedUSDT, PassiveUSDT: p.PassiveUSDT,
		DifferenceUSDT: p.DifferenceUSDT, ExternalUSDT: decimal(&c.flow), MaxDrawdownBps: decimal(&c.peakLoss),
		Balances: p.Balances, FeesUSDT: "0", SlippageUSDT: "0"}
	if c.dca != nil {
		equity, _ := valuation(c.dca)
		d.DCAUSDT = decimal(equity)
	}
	s.report.Daily = append(s.report.Daily, d)
	c.flow.SetInt64(0)
	c.peakLoss.SetInt64(0)
}

func (s *strategy) dailyIndex() map[string]*Day {
	days := map[string]*Day{}
	for i := range s.report.Daily {
		d := &s.report.Daily[i]
		days[d.Date] = d
	}
	for _, a := range s.report.Attempts {
		if a.State == "abstained" {
			days[utcDay(a.AtMS)].Refusals++
		}
	}
	return days
}
