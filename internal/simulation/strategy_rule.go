package simulation

import (
	"fmt"
	"math/big"
)

type StrategyRule struct {
	Entry      string `json:"entry"`
	Target     string `json:"target"`
	Stop       string `json:"stop"`
	Amount     string `json:"amount_usdt"`
	MaxEntries int    `json:"max_entries"`
}

func (a *Automation) strategy(s StrategyRule, budget *big.Rat) (automationRule, error) {
	entry, ee := number(s.Entry, false)
	target, te := number(s.Target, false)
	stop, se := number(s.Stop, false)
	amount, ae := number(s.Amount, false)
	if ee != nil || te != nil || se != nil || ae != nil || stop.Cmp(entry) >= 0 || entry.Cmp(target) >= 0 || amount.Cmp(budget) > 0 || s.MaxEntries < 1 || s.MaxEntries > 10000 {
		return nil, fmt.Errorf("require stop < entry < target, positive amount within budget and max_entries 1 to 10000")
	}
	r := a.b.rules[a.base]
	for _, price := range []*big.Rat{stop, entry, target} {
		if !new(big.Rat).Quo(price, r.tick).IsInt() {
			return nil, fmt.Errorf("strategy prices must be tick-aligned")
		}
	}
	size := multiple(new(big.Rat).Quo(amount, entry), r.lot, false)
	if !a.canExit(size) || r.max.Sign() > 0 && size.Cmp(r.max) > 0 {
		return nil, fmt.Errorf("untradeable strategy size")
	}
	var cycleID string
	entries := 0
	stopped := false
	return func(q Quote, p prices) (Decision, error) {
		// A breached stop stays latched even when a thin book delays the exit.
		if p.bid.Cmp(stop) <= 0 {
			stopped = true
		}
		if cycleID != "" {
			reason := "target"
			if stopped {
				reason = "stop"
			} else if p.bid.Cmp(target) < 0 {
				return wait(q, "holding"), nil
			}
			d, err := a.execute(q, p, nil, cycleID, reason)
			if d.Fill != nil {
				cycleID = ""
			} else if stopped {
				d.Reason = "stop_pending_" + d.Reason
				d.Cycle = cycleID
			}
			return d, err
		}
		if stopped {
			return wait(q, "halted"), nil
		}
		if entries >= s.MaxEntries {
			return wait(q, "entry_limit"), nil
		}
		if p.ask.Cmp(entry) > 0 {
			return wait(q, "above_entry"), nil
		}
		if a.b.book.holdings[quote].available.Cmp(amount) < 0 {
			return wait(q, "insufficient_budget"), nil
		}
		d, err := a.execute(q, p, amount, "", "entry")
		if d.Fill != nil {
			entries++
			cycleID = d.Cycle
		}
		return d, err
	}, nil
}
