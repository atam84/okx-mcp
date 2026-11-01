package buckets

import (
	"math/big"
	"sort"
	"time"
)

// Fill is one filled trade of a trading asset, with amounts already in USDT.
type Fill struct {
	Time time.Time
	// Order identifies the order across pairs, for example "ADAUSDT#123".
	Order string
	Buy   bool
	// Qty is the base asset bought or sold, before commission.
	Qty *big.Rat
	// Value is the quote amount in USDT.
	Value *big.Rat
	// BaseFee is commission paid in the base asset itself.
	BaseFee *big.Rat
	// FeeUSDT is commission paid in any other asset, in USDT.
	FeeUSDT *big.Rat
}

// Sale is one sell order's result against the average cost before it.
type Sale struct {
	Time  time.Time // last fill
	Order string
	PnL   *big.Rat
	Cost  *big.Rat // average cost of the quantity sold
}

// DatedAmount is an amount at a time, such as the fee of one fill.
type DatedAmount struct {
	Time   time.Time
	Amount *big.Rat
}

// Ledger is one asset's trading result since its opening.
type Ledger struct {
	Quantity *big.Rat // tracked quantity held
	Cost     *big.Rat // total USDT cost of Quantity
	Realized *big.Rat
	// Unmatched is quantity sold beyond the tracked quantity, which has no
	// cost; it means coins arrived without a trade (deposit, Convert, Earn).
	Unmatched *big.Rat
	Sales     []Sale
	Fees      []DatedAmount // USDT fee of every fill
}

// AvgCost is the tracked quantity's average USDT cost, or nil when none is held.
func (l Ledger) AvgCost() *big.Rat {
	if l.Quantity.Sign() <= 0 {
		return nil
	}
	return new(big.Rat).Quo(l.Cost, l.Quantity)
}

func orZero(n *big.Rat) *big.Rat {
	if n == nil {
		return new(big.Rat)
	}
	return n
}

// Replay applies fills, in time order, to an opening position using average
// cost: a buy adds its quantity (net of base-asset commission) at its USDT cost
// including commission; a sell realizes its USDT proceeds, net of commission,
// minus the average cost of what it sold.
func Replay(openQty, openPrice *big.Rat, fills []Fill) Ledger {
	l := Ledger{
		Quantity: new(big.Rat).Set(openQty), Cost: new(big.Rat).Mul(openQty, openPrice),
		Realized: new(big.Rat), Unmatched: new(big.Rat), Sales: []Sale{}, Fees: []DatedAmount{},
	}
	fills = append([]Fill(nil), fills...)
	sort.SliceStable(fills, func(i, j int) bool { return fills[i].Time.Before(fills[j].Time) })
	saleIndex := map[string]int{}
	for _, f := range fills {
		qty, value, baseFee, feeUSDT := orZero(f.Qty), orZero(f.Value), orZero(f.BaseFee), orZero(f.FeeUSDT)
		if qty.Sign() <= 0 {
			continue
		}
		unit := new(big.Rat).Quo(value, qty) // USDT price of this fill
		l.Fees = append(l.Fees, DatedAmount{Time: f.Time, Amount: new(big.Rat).Add(feeUSDT, new(big.Rat).Mul(baseFee, unit))})
		if f.Buy {
			l.Quantity.Add(l.Quantity, new(big.Rat).Sub(qty, baseFee))
			l.Cost.Add(l.Cost, new(big.Rat).Add(value, feeUSDT))
			continue
		}
		// A commission taken in the base asset leaves inventory with no proceeds.
		out := new(big.Rat).Add(qty, baseFee)
		proceeds := new(big.Rat).Sub(value, feeUSDT)
		matched := new(big.Rat).Set(out)
		if l.Quantity.Cmp(matched) < 0 {
			matched.Set(l.Quantity)
			if matched.Sign() < 0 {
				matched.SetInt64(0)
			}
		}
		cost := new(big.Rat)
		if avg := l.AvgCost(); avg != nil {
			cost.Mul(avg, matched)
		}
		// Only the matched share of the proceeds has a known cost.
		matchedProceeds := new(big.Rat).Mul(proceeds, new(big.Rat).Quo(matched, out))
		pnl := new(big.Rat).Sub(matchedProceeds, cost)
		l.Unmatched.Add(l.Unmatched, new(big.Rat).Sub(out, matched))
		l.Quantity.Sub(l.Quantity, matched)
		l.Cost.Sub(l.Cost, cost)
		if matched.Sign() == 0 {
			continue
		}
		l.Realized.Add(l.Realized, pnl)
		if i, ok := saleIndex[f.Order]; ok {
			s := &l.Sales[i]
			s.Time, s.PnL, s.Cost = f.Time, s.PnL.Add(s.PnL, pnl), s.Cost.Add(s.Cost, cost)
			continue
		}
		saleIndex[f.Order] = len(l.Sales)
		l.Sales = append(l.Sales, Sale{Time: f.Time, Order: f.Order, PnL: pnl, Cost: cost})
	}
	return l
}

// WeekStart is the Monday 00:00 UTC that starts t's week.
func WeekStart(t time.Time) time.Time {
	t = t.UTC()
	back := (int(t.Weekday()) + 6) % 7
	return time.Date(t.Year(), t.Month(), t.Day()-back, 0, 0, 0, 0, time.UTC)
}

// Week is one week's realized trading result.
type Week struct {
	Start    time.Time
	Realized *big.Rat
	Orders   int // sell orders closed
	Wins     int
	Losses   int
	Fees     *big.Rat
}

// Weekly groups sales and fees into weeks from the week of from to the week of
// now, newest first, keeping at most max weeks. Empty weeks are included.
func Weekly(sales []Sale, fees []DatedAmount, from, now time.Time, max int) []Week {
	weeks := []Week{}
	index := map[time.Time]int{}
	for w := WeekStart(now); !w.Before(WeekStart(from)) && len(weeks) < max; w = w.AddDate(0, 0, -7) {
		index[w] = len(weeks)
		weeks = append(weeks, Week{Start: w, Realized: new(big.Rat), Fees: new(big.Rat)})
	}
	for _, s := range sales {
		i, ok := index[WeekStart(s.Time)]
		if !ok {
			continue
		}
		w := &weeks[i]
		w.Realized.Add(w.Realized, s.PnL)
		w.Orders++
		if s.PnL.Sign() > 0 {
			w.Wins++
		} else {
			w.Losses++
		}
	}
	for _, f := range fees {
		if i, ok := index[WeekStart(f.Time)]; ok {
			weeks[i].Fees.Add(weeks[i].Fees, f.Amount)
		}
	}
	return weeks
}
