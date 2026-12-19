package simulation

import (
	"fmt"
	"math/big"
)

type Grid struct {
	Levels []string `json:"levels"`
}

// Check saleability after the fee in base units, rounded as in broker.fill.
func (a *Automation) canExit(size *big.Rat) bool {
	rate, _ := number(a.fee, true)
	fee := new(big.Rat).Mul(rate, size)
	fee.Quo(fee, big.NewRat(10000, 1))
	rules := a.b.rules[a.base]
	net := new(big.Rat).Sub(size, multiple(fee, big.NewRat(1, 1_000_000_000_000_000_000), true))
	return multiple(net, rules.lot, false).Cmp(rules.min) >= 0
}

func (a *Automation) grid(g Grid, budget *big.Rat) (automationRule, error) {
	n := len(g.Levels) - 1
	if n < 1 || n > 100 {
		return nil, fmt.Errorf("grid requires 2 to 101 levels")
	}
	levels := make([]*big.Rat, n+1)
	capital := make([]*big.Rat, n)
	open := make([]string, n)
	r := a.b.rules[a.base]
	for i, raw := range g.Levels {
		price, err := number(raw, false)
		if err != nil || !new(big.Rat).Quo(price, r.tick).IsInt() || i > 0 && price.Cmp(levels[i-1]) <= 0 {
			return nil, fmt.Errorf("grid prices must be positive, strictly increasing and tick-aligned")
		}
		levels[i] = price
		if i < n {
			capital[i] = new(big.Rat).Quo(budget, big.NewRat(int64(n), 1))
			qty := multiple(new(big.Rat).Quo(capital[i], price), r.lot, false)
			if !a.canExit(qty) || r.max.Sign() > 0 && qty.Cmp(r.max) > 0 {
				return nil, fmt.Errorf("invalid grid size at level %s after rounding and fees", raw)
			}
		}
	}
	return func(q Quote, p prices) (Decision, error) {
		// Exit first. Keep each interval's losses separate, and never reinvest gains.
		for i, id := range open {
			if id == "" || p.bid.Cmp(levels[i+1]) < 0 {
				continue
			}
			d, err := a.execute(q, p, nil, id, "grid_exit")
			d.Level = decimal(levels[i])
			if d.Fill != nil {
				c := a.b.book.cycles[id]
				if c.recovered.Cmp(c.principal) < 0 {
					capital[i].Sub(capital[i], new(big.Rat).Sub(c.principal, &c.recovered))
				}
				open[i] = ""
			}
			return d, err
		}
		for i := n - 1; i >= 0; i-- {
			if open[i] != "" || p.ask.Cmp(levels[i]) > 0 {
				continue
			}
			d, err := a.execute(q, p, capital[i], "", "grid_entry")
			d.Level = decimal(levels[i])
			if d.Fill != nil {
				open[i] = d.Cycle
			}
			return d, err
		}
		return wait(q, "no_grid_signal"), nil
	}, nil
}
