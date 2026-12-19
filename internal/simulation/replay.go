package simulation

import (
	"fmt"
	"math/big"
	"slices"
	"strings"
)

type Stress struct {
	ExtraLatencyMS int64 `json:"extra_latency_ms,omitempty"`
	AdverseBps     int64 `json:"adverse_bps,omitempty"`
	RemoveBps      int64 `json:"remove_liquidity_bps,omitempty"`
	ExtraFeeBps    int64 `json:"extra_fee_bps,omitempty"`
}

type Statistics struct {
	Abstained      int    `json:"abstained"`
	Unfilled       int    `json:"unfilled"`
	PartialEntries int    `json:"partial_entries"`
	Open           int    `json:"open"`
	Closed         int    `json:"closed"`
	Profitable     int    `json:"profitable"`
	FeesUSDT       string `json:"fees_usdt"`
	SlippageUSDT   string `json:"slippage_usdt"`
	ClosedNetUSDT  string `json:"closed_net_usdt"`
	DifferenceUSDT string `json:"difference_usdt"`
}

type Minute struct {
	EndMS  int64  `json:"end_ms"`
	High   string `json:"high"`
	Low    string `json:"low"`
	Close  string `json:"close"`
	Volume string `json:"volume"`
}

// Optional one-minute confirmation. The breakout candle never participates
// in the EMA or the volume baseline against which it is tested.
func confirmation(p Plan) (bool, error) {
	if p.Minutes == nil {
		return true, nil
	}
	if len(p.Minutes) < 21 || len(p.Minutes) > 600 {
		return false, fmt.Errorf("supply 21 to 600 closed minutes")
	}
	end := p.AtMS / 60000 * 60000
	ema := new(big.Rat)
	volumes := []*big.Rat{}
	last := len(p.Minutes) - 1
	var prevLow, prevHigh *big.Rat
	for i, m := range p.Minutes {
		h, e1 := number(m.High, false)
		l, e2 := number(m.Low, false)
		c, e3 := number(m.Close, false)
		v, e4 := number(m.Volume, true)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || m.Volume == "" || l.Cmp(c) > 0 || h.Cmp(c) < 0 ||
			m.EndMS < 0 || m.EndMS != end-int64(last-i)*60000 {
			return false, fmt.Errorf("invalid, unaligned or incomplete minute %d", i)
		}
		if i == last {
			if p.Regime == "downtrend" {
				return prevHigh.Cmp(ema) >= 0 && c.Cmp(prevLow) < 0, nil
			}
			slices.SortFunc(volumes, func(x, y *big.Rat) int { return x.Cmp(y) })
			median := new(big.Rat).Add(volumes[9], volumes[10])
			median.Quo(median, big.NewRat(2, 1))
			return prevLow.Cmp(ema) <= 0 && c.Cmp(prevHigh) > 0 && v.Cmp(median) > 0, nil
		}
		prevLow, prevHigh = l, h
		if i >= last-20 {
			volumes = append(volumes, v)
		}
		if i < 20 {
			ema.Add(ema, c)
			if i == 19 {
				ema.Quo(ema, big.NewRat(20, 1))
			}
		} else {
			delta := new(big.Rat).Sub(c, ema)
			ema.Add(ema, delta.Mul(delta, big.NewRat(2, 21)))
		}
	}
	return false, nil
}

func RunBacktest(in Backtest) (BacktestReport, error) {
	out, err := executeBacktest(in)
	if err == nil && in.Model != nil {
		out.Model, err = compareModel(in, out)
	}
	if err != nil || in.Stress == nil {
		return out, err
	}
	cfg := *in.Stress
	if cfg.AdverseBps < 0 || cfg.AdverseBps >= 10000 || cfg.RemoveBps < 0 || cfg.RemoveBps > 10000 ||
		cfg.ExtraLatencyMS < 0 || cfg.ExtraLatencyMS > dayMS || cfg.ExtraFeeBps < 0 || cfg.ExtraFeeBps >= 10000 {
		return BacktestReport{}, fmt.Errorf("invalid stress parameters")
	}
	in.Plans = slices.Clone(in.Plans)
	in.Events = slices.Clone(in.Events)
	for i, p := range in.Plans {
		fee, _ := number(p.FeeBps, true)
		fee.Add(fee, big.NewRat(cfg.ExtraFeeBps, 1))
		if fee.Cmp(big.NewRat(10000, 1)) >= 0 {
			return BacktestReport{}, fmt.Errorf("stressed commission too high")
		}
		in.Plans[i].FeeBps = decimal(fee)
		in.Plans[i].LatencyMS += cfg.ExtraLatencyMS
	}
	markets := map[string]filters{}
	for _, m := range in.Markets {
		tick, _ := number(m.TickSize, false)
		lot, _ := number(m.LotSize, false)
		markets[strings.ToUpper(strings.TrimSpace(m.Asset))] = filters{tick: tick, lot: lot}
	}
	for i, e := range in.Events {
		if e.Kind != "bid" && e.Kind != "ask" {
			continue
		}
		price, _ := number(e.Price, false)
		qty, _ := number(e.Quantity, false)
		move := cfg.AdverseBps
		if e.Kind == "bid" {
			move = -move
		}
		rule := markets[strings.ToUpper(strings.TrimSpace(e.Asset))]
		price = multiple(fraction(price, 10000+move), rule.tick, e.Kind == "ask")
		qty = multiple(fraction(qty, 10000-cfg.RemoveBps), rule.lot, false)
		if price.Sign() == 0 || qty.Sign() == 0 {
			in.Events[i] = Action{ID: e.ID, AtMS: e.AtMS, Kind: "tick"}
			continue
		}
		in.Events[i].Price, in.Events[i].Quantity = decimal(price), decimal(qty)
	}
	stressed, err := executeBacktest(in)
	if err != nil {
		return BacktestReport{}, fmt.Errorf("stress: %w", err)
	}
	out.Stressed = &stressed.Summary
	return out, nil
}

var precisionStep = big.NewRat(1, 1_000_000_000_000_000_000)

func parsed(raw string) *big.Rat {
	x, _ := new(big.Rat).SetString(raw)
	return x
}

// Measure execution prices against the mark frozen when each order was
// submitted. Costs are already reflected in the ledger, never deducted twice.
func (s *strategy) summarize() {
	orders := map[string]Order{}
	for _, o := range s.report.Broker.Orders {
		orders[o.ID] = o
	}
	rows := map[string]*Attempt{}
	stats := Statistics{DifferenceUSDT: s.report.Broker.Portfolio.DifferenceUSDT}
	fees, slip, realized := new(big.Rat), new(big.Rat), new(big.Rat)
	for i := range s.report.Attempts {
		a := &s.report.Attempts[i]
		rows[a.ID] = a
		a.FeesUSDT, a.SlippageUSDT = "0", "0"
		if o, ok := orders[a.ID]; ok {
			filled := new(big.Rat).Sub(parsed(o.Quantity), parsed(o.Remaining))
			a.Filled = decimal(filled)
			if filled.Sign() > 0 && parsed(o.Remaining).Sign() > 0 {
				stats.PartialEntries++
			}
		}
		switch a.State {
		case "abstained":
			stats.Abstained++
		case "unfilled":
			stats.Unfilled++
		case "closed":
			stats.Closed++
			net := parsed(a.ResultUSDT)
			realized.Add(realized, net)
			if net.Sign() > 0 {
				stats.Profitable++
			}
		default:
			stats.Open++
		}
	}
	days := s.dailyIndex()
	for _, f := range s.report.Broker.Fills {
		o := orders[f.OrderID]
		a := rows[o.CycleID]
		px, qty, fee := parsed(f.Price), parsed(f.Quantity), parsed(f.Fee)
		if f.FeeAsset != quote {
			fee.Mul(fee, px)
		}
		diff := new(big.Rat).Sub(px, s.reference[o.ID])
		if o.Side == "sell" {
			diff.Neg(diff)
		}
		diff.Mul(diff, qty)
		d := days[utcDay(f.AtMS)]
		d.FeesUSDT = decimal(new(big.Rat).Add(parsed(d.FeesUSDT), fee))
		d.SlippageUSDT = decimal(new(big.Rat).Add(parsed(d.SlippageUSDT), diff))
		fees.Add(fees, fee)
		slip.Add(slip, diff)
		a.FeesUSDT = decimal(new(big.Rat).Add(parsed(a.FeesUSDT), fee))
		a.SlippageUSDT = decimal(new(big.Rat).Add(parsed(a.SlippageUSDT), diff))
	}
	stats.FeesUSDT, stats.SlippageUSDT, stats.ClosedNetUSDT = decimal(fees), decimal(slip), decimal(realized)
	s.report.Summary = stats
}
