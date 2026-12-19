package simulation

import (
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
)

const dayMS = 86_400_000

// Receipts in USDT can have twice the precision of a base quantity.
var observedBalance = regexp.MustCompile(`^[0-9]{1,64}(\.[0-9]{1,40})?$`)

// RiskLimits belongs to the journal's immutable initial configuration.
// Zero-valued fields select the illustrative settings in the project spec.
type RiskLimits struct {
	MaxSizeBps   int64 `json:"max_size_bps,omitempty" jsonschema:"maximum cycle notional relative to equity, default 500"`
	BudgetBps    int64 `json:"budget_bps,omitempty" jsonschema:"stress loss budget per cycle relative to equity, default 5"`
	StressBps    int64 `json:"stress_bps,omitempty" jsonschema:"assumed adverse move plus stressed costs relative to notional, default 70"`
	MaxCycles    int64 `json:"max_cycles,omitempty" jsonschema:"maximum simultaneous cycles, default 2, one per group"`
	DailyLossBps int64 `json:"daily_loss_bps,omitempty" jsonschema:"daily tactical loss relative to UTC opening equity, default 50"`
	DrawdownBps  int64 `json:"drawdown_bps,omitempty" jsonschema:"flow-adjusted peak decline, default 500"`
	LossStreak   int64 `json:"loss_streak,omitempty" jsonschema:"consecutive losing cycles before an asset pause, default 3"`
	PauseMS      int64 `json:"pause_ms,omitempty" jsonschema:"pause duration per asset, default 1800000"`
}

type RiskReport struct {
	Limits            RiskLimits  `json:"limits"`
	DayStartUSDT      string      `json:"day_start_usdt"`
	DailyTacticalUSDT string      `json:"daily_tactical_usdt" jsonschema:"change in managed minus passive since the UTC day began"`
	AdjustedPeakUSDT  string      `json:"adjusted_peak_usdt"`
	DrawdownBps       string      `json:"drawdown_bps"`
	SizeCapUSDT       string      `json:"size_cap_usdt"`
	BudgetUSDT        string      `json:"budget_usdt"`
	ActiveCycles      int         `json:"active_cycles"`
	Blocks            []string    `json:"blocks" jsonschema:"global entry suspensions, asset pauses and size checks are separate"`
	Assets            []AssetRisk `json:"assets"`
	Log               []RiskEvent `json:"log"`
}

type AssetRisk struct {
	Asset         string `json:"asset"`
	Group         string `json:"group"`
	Losses        int64  `json:"consecutive_losses"`
	PausedUntilMS int64  `json:"paused_until_ms,omitempty"`
}

type RiskEvent struct {
	EventID string `json:"event_id"`
	AtMS    int64  `json:"at_ms"`
	Action  string `json:"action"`
	OrderID string `json:"order_id,omitempty"`
	Reason  string `json:"reason"`
	Note    string `json:"note,omitempty"`
}

type riskState struct {
	limits                  RiskLimits
	assets                  map[string]*AssetRisk
	fees                    map[string]*big.Rat
	equity, gap, peak       *big.Rat
	dayEquity, dayGap       *big.Rat
	dailyStop, drawdownStop bool
	incidents               map[string]bool
	mismatches              map[string]bool
	log                     []RiskEvent
}

func newRiskState(limits RiskLimits, markets []Market, l *ledger) (*riskState, error) {
	for _, p := range []struct {
		field         *int64
		fallback, max int64
	}{
		{&limits.MaxSizeBps, 500, 10000}, {&limits.BudgetBps, 5, 10000}, {&limits.StressBps, 70, 10000},
		{&limits.MaxCycles, 2, 100}, {&limits.DailyLossBps, 50, 10000}, {&limits.DrawdownBps, 500, 10000},
		{&limits.LossStreak, 3, 1000}, {&limits.PauseMS, 1800000, 365 * dayMS},
	} {
		if *p.field == 0 {
			*p.field = p.fallback
		}
		if *p.field < 0 || *p.field > p.max {
			return nil, fmt.Errorf("invalid risk limits")
		}
	}
	r := &riskState{limits: limits, assets: map[string]*AssetRisk{}, fees: map[string]*big.Rat{}, incidents: map[string]bool{}, mismatches: map[string]bool{}, log: []RiskEvent{}}
	for _, m := range markets {
		asset := strings.ToUpper(strings.TrimSpace(m.Asset))
		group := strings.ToUpper(strings.TrimSpace(m.Group))
		if group == "" {
			group = asset
		}
		if !identifier.MatchString(group) {
			return nil, fmt.Errorf("invalid risk group for %s", asset)
		}
		r.assets[asset] = &AssetRisk{Asset: asset, Group: group}
	}
	r.equity, r.gap = valuation(l)
	if r.equity.Sign() <= 0 {
		return nil, fmt.Errorf("risk limits require positive starting equity")
	}
	r.peak = new(big.Rat).Set(r.equity)
	r.startDay()
	return r, nil
}

func valuation(l *ledger) (*big.Rat, *big.Rat) {
	reserved := l.reservations()
	equity, passive := new(big.Rat), new(big.Rat)
	for asset, h := range l.holdings {
		equity.Add(equity, new(big.Rat).Mul(h.total(reserved[asset]), h.price))
		passive.Add(passive, new(big.Rat).Mul(h.passive, h.price))
	}
	return equity, new(big.Rat).Sub(equity, passive)
}

func fraction(x *big.Rat, bps int64) *big.Rat { return new(big.Rat).Mul(x, big.NewRat(bps, 10000)) }

func (r *riskState) startDay() {
	// Freeze the last known valuation before the first event of the new day.
	r.dayEquity, r.dayGap = r.equity, r.gap
	r.dailyStop = false
}

func (r *riskState) drawdown() *big.Rat {
	if r.peak.Sign() == 0 {
		return new(big.Rat)
	}
	d := new(big.Rat).Sub(r.peak, r.equity)
	return d.Quo(d, r.peak).Mul(d, big.NewRat(10000, 1))
}

func (r *riskState) record(b *broker, event, action, order, reason, note string) {
	r.log = append(r.log, RiskEvent{EventID: event, AtMS: b.now, Action: action, OrderID: order, Reason: reason, Note: note})
}

func (r *riskState) blocks() []string {
	out := []string{}
	for reason := range r.incidents {
		out = append(out, reason)
	}
	for asset := range r.mismatches {
		out = append(out, "balance_mismatch:"+asset)
	}
	if r.dailyStop {
		out = append(out, "daily_loss")
	}
	if r.drawdownStop {
		out = append(out, "drawdown")
	}
	if r.equity.Sign() == 0 {
		out = append(out, "empty_portfolio")
	}
	slices.Sort(out)
	return out
}

func (r *riskState) update(b *broker, event string, flow bool) {
	equity, gap := valuation(b.book)
	if flow && r.equity.Sign() > 0 {
		// A deposit or withdrawal must not change the drawdown percentage.
		r.peak.Mul(r.peak, new(big.Rat).Quo(equity, r.equity))
	}
	r.equity, r.gap = equity, gap
	if equity.Cmp(r.peak) > 0 {
		r.peak.Set(equity)
	}
	loss := new(big.Rat).Sub(r.dayGap, gap)
	if !r.dailyStop && loss.Sign() > 0 && loss.Cmp(fraction(r.dayEquity, r.limits.DailyLossBps)) >= 0 {
		r.dailyStop = true
		r.record(b, event, "suspend", "", "daily_loss", "")
	}
	if !r.drawdownStop && r.drawdown().Cmp(big.NewRat(r.limits.DrawdownBps, 1)) >= 0 {
		r.drawdownStop = true
		r.record(b, event, "suspend", "", "drawdown", "")
	}
	if len(b.active) == 0 {
		return
	}
	// Iterate in submission order, never map order, for reproducible logs.
	for _, o := range b.orders {
		if !o.exit && b.active[o.CycleID] == o {
			r.checkPending(b, o, event, o.limit)
		}
	}
}

func (r *riskState) checkSize(asset string, qty, price, mark *big.Rat, now int64) string {
	if reasons := r.blocks(); len(reasons) > 0 {
		return reasons[0]
	}
	if now < r.assets[asset].PausedUntilMS {
		return "asset_pause"
	}
	if price.Cmp(mark) < 0 {
		price = mark
	}
	size := new(big.Rat).Mul(qty, price)
	if size.Cmp(fraction(r.equity, r.limits.MaxSizeBps)) > 0 {
		return "size_cap"
	}
	if fraction(size, r.limits.StressBps).Cmp(fraction(r.equity, r.limits.BudgetBps)) > 0 {
		return "stress_budget"
	}
	return ""
}

// Count each committed entry once from submission to complete settlement.
// An expired partial entry and an exit in progress still occupy their slot.
func (r *riskState) exposure(b *broker, asset string) (int, bool) {
	n, correlated := 0, false
	for _, o := range b.orders {
		if o.exit {
			continue
		}
		c := b.book.cycles[o.ID]
		if b.active[o.ID] != o && (c == nil || c.closed) {
			continue
		}
		n++
		if asset != "" && r.assets[o.Asset].Group == r.assets[asset].Group {
			correlated = true
		}
	}
	return n, correlated
}

func (r *riskState) admit(b *broker, a Action, size, price *big.Rat) bool {
	reason := r.checkSize(a.Asset, size, price, b.book.holdings[a.Asset].price, b.now)
	if reason == "" {
		count, sameGroup := r.exposure(b, a.Asset)
		switch {
		case sameGroup:
			reason = "correlated_group"
		case int64(count) >= r.limits.MaxCycles:
			reason = "max_cycles"
		}
	}
	if reason == "" {
		return true
	}
	r.record(b, a.ID, "refuse", a.ID, reason, "")
	return false
}

func (r *riskState) checkPending(b *broker, o *pending, event string, price *big.Rat) bool {
	if price.Cmp(o.limit) < 0 {
		price = o.limit
	}
	reason := r.checkSize(o.Asset, o.original, price, b.book.holdings[o.Asset].price, b.now)
	if reason == "" {
		return true
	}
	b.finish(o, "cancelled")
	r.record(b, event, "cancel", o.ID, reason, "")
	return false
}

func (r *riskState) charge(id string, fee, mark *big.Rat) {
	if r.fees[id] == nil {
		r.fees[id] = new(big.Rat)
	}
	r.fees[id].Add(r.fees[id], new(big.Rat).Mul(fee, mark))
}

func (r *riskState) settle(b *broker, c *cycle) {
	// Compare the final receipt and any unspent change with passive
	// ownership of the principal, including third-currency commissions.
	net := new(big.Rat).Sub(&c.recovered, c.principal)
	net.Mul(net, b.book.holdings[c.spentAsset].price)
	net.Add(net, new(big.Rat).Mul(c.held, b.book.holdings[c.heldAsset].price))
	if fee := r.fees[c.id]; fee != nil {
		net.Sub(net, fee)
		delete(r.fees, c.id)
	}
	asset := r.assets[c.base]
	if net.Sign() >= 0 {
		asset.Losses = 0
		return
	}
	asset.Losses++
	if asset.Losses >= r.limits.LossStreak {
		asset.PausedUntilMS = b.now + r.limits.PauseMS
		asset.Losses = 0
		r.record(b, b.fills[len(b.fills)-1].EventID, "pause", c.id, "loss_streak", c.base)
	}
}

func (r *riskState) control(b *broker, a Action) error {
	if len(a.Note) > 256 {
		return fmt.Errorf("risk note exceeds 256 bytes")
	}
	if a.Kind == "mark" || a.Kind == "reconcile" {
		h := b.book.holdings[a.Asset]
		if h == nil {
			return fmt.Errorf("unknown asset for %s", a.Kind)
		}
		if a.Kind == "mark" {
			price, err := number(a.Price, false)
			if err != nil || a.Asset == quote || a.Quantity != "" {
				return fmt.Errorf("mark requires a non-USDT asset and positive price only")
			}
			h.price = price
			return nil
		}
		if !observedBalance.MatchString(a.Quantity) || a.Price != "" {
			return fmt.Errorf("reconcile requires a nonnegative quantity only")
		}
		expected, _ := new(big.Rat).SetString(a.Quantity)
		actual := h.total(b.book.reservations()[a.Asset])
		if actual.Cmp(expected) != 0 {
			r.mismatches[a.Asset] = true
			r.incidents["reconciliation_required"] = true
			r.record(b, a.ID, "suspend", "", "balance_mismatch", a.Asset)
		} else {
			delete(r.mismatches, a.Asset)
			r.record(b, a.ID, "verified", "", "balance_match", a.Asset)
		}
		return nil
	}
	if a.Asset != "" || a.Quantity != "" || a.Price != "" {
		return fmt.Errorf("unexpected fields for %s", a.Kind)
	}
	if a.Kind == "resume" {
		if strings.TrimSpace(a.Note) == "" {
			return fmt.Errorf("resume requires an explanatory note")
		}
		if len(r.mismatches) != 0 || r.dailyStop || r.drawdown().Cmp(big.NewRat(r.limits.DrawdownBps, 1)) >= 0 {
			r.record(b, a.ID, "refuse", "", "resume_blocked", a.Note)
			return nil
		}
		clear(r.incidents)
		r.drawdownStop = false
		r.record(b, a.ID, "resume", "", "reviewed", a.Note)
		return nil
	}
	r.incidents[a.Kind] = true
	r.record(b, a.ID, "suspend", "", a.Kind, a.Note)
	return nil
}

func (r *riskState) report(b *broker) *RiskReport {
	n, _ := r.exposure(b, "")
	out := &RiskReport{Limits: r.limits, DayStartUSDT: decimal(r.dayEquity), DailyTacticalUSDT: decimal(new(big.Rat).Sub(r.gap, r.dayGap)),
		AdjustedPeakUSDT: decimal(r.peak), DrawdownBps: decimal(r.drawdown()), SizeCapUSDT: decimal(fraction(r.equity, r.limits.MaxSizeBps)),
		BudgetUSDT: decimal(fraction(r.equity, r.limits.BudgetBps)), ActiveCycles: n, Blocks: r.blocks(), Log: r.log, Assets: []AssetRisk{}}
	for _, asset := range b.book.assets {
		if s := r.assets[asset]; s != nil {
			row := *s
			if b.now >= row.PausedUntilMS {
				row.PausedUntilMS = 0
			}
			out.Assets = append(out.Assets, row)
		}
	}
	return out
}
