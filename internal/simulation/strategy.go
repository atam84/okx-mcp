package simulation

import (
	"cmp"
	"fmt"
	"io"
	"math/big"
	"slices"
	"strings"
)

// Backtest contains only decisions and observations known at their timestamps.
// The strategy owns the order stream. The caller cannot inject arbitrary fills.
type Backtest struct {
	Model      *ModelSplit  `json:"model,omitempty"`
	DCA        *DCA         `json:"dca,omitempty"`
	Stress     *Stress      `json:"stress,omitempty"`
	SellAssets []string     `json:"sell_assets,omitempty"`
	Initial    []Allocation `json:"initial"`
	Markets    []Market     `json:"markets"`
	Risk       RiskLimits   `json:"risk,omitempty"`
	Plans      []Plan       `json:"plans"`
	Events     []Action     `json:"events"`
}

type Plan struct {
	Minutes          []Minute `json:"minutes,omitempty"`
	ExitToleranceBps int64    `json:"exit_tolerance_bps,omitempty"`
	ID               string   `json:"id"`
	AtMS             int64    `json:"at_ms"`
	Asset            string   `json:"asset"`
	Regime           string   `json:"regime"`
	Price            string   `json:"price"`
	Quantity         string   `json:"quantity"`
	TargetBps        int64    `json:"target_bps,omitempty"`
	StopBps          int64    `json:"stop_bps,omitempty"`
	HoldMS           int64    `json:"hold_ms,omitempty"`
	TTLMS            int64    `json:"ttl_ms,omitempty"`
	LatencyMS        int64    `json:"latency_ms,omitempty"`
	FeeBps           string   `json:"fee_bps,omitempty"`
}

type Attempt struct {
	inputs       []float64
	horizon      int64
	Filled       string `json:"filled,omitempty"`
	ResultUSDT   string `json:"result_usdt,omitempty"`
	FeesUSDT     string `json:"fees_usdt"`
	SlippageUSDT string `json:"slippage_usdt"`
	ID           string `json:"id"`
	Asset        string `json:"asset"`
	Regime       string `json:"regime"`
	AtMS         int64  `json:"at_ms"`
	EndMS        int64  `json:"end_ms"`
	State        string `json:"state"`
	Reason       string `json:"reason,omitempty"`
	Trigger      string `json:"trigger,omitempty"`
	Target       string `json:"target,omitempty"`
	Stop         string `json:"stop,omitempty"`
	Unit         string `json:"unit,omitempty"`
	Net          string `json:"net,omitempty"`
}

type BacktestReport struct {
	Alerts    []Alert      `json:"alerts"`
	Model     *ModelReport `json:"model,omitempty"`
	testStart *big.Rat
	Daily     []Day        `json:"daily"`
	Summary   Statistics   `json:"summary"`
	Stressed  *Statistics  `json:"stressed,omitempty"`
	Attempts  []Attempt    `json:"attempts"`
	Broker    BrokerReport `json:"broker"`
}

func DecodeBacktest(r io.Reader) (Backtest, error) {
	var in Backtest
	err := decode(r, &in)
	return in, err
}

type trade struct {
	plan         Plan
	attempt      *Attempt
	target, stop *big.Rat
}

type strategy struct {
	reference   map[string]*big.Rat
	end         int64
	sellAllowed map[string]bool
	b           *broker
	live        []*trade
	report      BacktestReport
}

func (p *Plan) normalize() error {
	p.Asset = strings.ToUpper(strings.TrimSpace(p.Asset))
	if p.TargetBps == 0 {
		p.TargetBps = 60
	}
	if p.StopBps == 0 {
		p.StopBps = 40
	}
	if p.TTLMS == 0 {
		p.TTLMS = 3000
	}
	if p.HoldMS == 0 {
		p.HoldMS = 300000
	}
	if p.TargetBps < 1 || p.TargetBps >= 10000 || p.StopBps < 1 || p.StopBps >= 10000 ||
		p.ExitToleranceBps < 0 || p.ExitToleranceBps >= 10000 || p.LatencyMS < 0 || p.LatencyMS > dayMS*2 || p.TTLMS < 1 || p.TTLMS > dayMS || p.HoldMS < p.TTLMS || p.HoldMS > dayMS {
		return fmt.Errorf("invalid barriers or timing for plan %q", p.ID)
	}
	if !identifier.MatchString(p.ID) || len(p.ID) > 48 || strings.HasPrefix(p.ID, "__") || p.AtMS < 0 || p.AtMS > 253402300799999-dayMS {
		return fmt.Errorf("invalid plan id or time")
	}
	return nil
}

func (s *strategy) enter(p Plan) error {
	b := s.b
	rule, ok := b.rules[p.Asset]
	price, err := number(p.Price, false)
	if !ok || err != nil {
		return fmt.Errorf("plan %s requires a declared market and positive limit", p.ID)
	}
	a := Attempt{ID: p.ID, Asset: p.Asset, Regime: p.Regime, AtMS: p.AtMS, EndMS: p.AtMS, State: "abstained"}
	s.report.Attempts = append(s.report.Attempts, a)
	row := &s.report.Attempts[len(s.report.Attempts)-1]
	row.inputs = features(p, b.book.holdings[p.Asset].price)
	row.horizon = p.AtMS + p.HoldMS + p.TTLMS
	bear := p.Regime == "downtrend"
	if !bear && p.Regime != "uptrend" {
		row.Reason = "regime"
		return nil
	}
	if p.LatencyMS >= p.TTLMS {
		row.State = "unfilled"
		row.Reason = "latency_exceeds_ttl"
		row.EndMS = min(s.end, p.AtMS+p.TTLMS)
		return nil
	}
	ok, err = confirmation(p)
	if err != nil {
		return fmt.Errorf("%s: %w", p.ID, err)
	}
	if !ok {
		row.Reason = "minute_unconfirmed"
		return nil
	}
	side, sign := "buy", int64(1)
	if bear {
		if !s.sellAllowed[p.Asset] {
			row.Reason = "sale_not_authorized"
			return nil
		}
		side, sign = "sell", -1
	}
	limit := multiple(price, rule.tick, bear)
	order := Action{ID: p.ID, AtMS: p.AtMS, Kind: side, Asset: p.Asset, Quantity: p.Quantity, Price: p.Price, TTLMS: p.TTLMS, LatencyMS: p.LatencyMS, FeeBps: p.FeeBps}
	if _, err := b.appendEvents([]Action{order}); err != nil {
		row.Reason = err.Error()
		return nil
	}
	if b.active[p.ID] == nil {
		row.Reason = b.risk.log[len(b.risk.log)-1].Reason
		return nil
	}
	s.reference[p.ID] = b.book.holdings[p.Asset].price
	target := fraction(limit, 10000+sign*p.TargetBps)
	stop := fraction(limit, 10000-sign*p.StopBps)
	row.State, row.Target, row.Stop = "working", decimal(target), decimal(stop)
	s.live = append(s.live, &trade{plan: p, attempt: row, target: target, stop: stop})
	return nil
}

// A mark triggers a limit exit. It supplies no liquidity, so only a
// subsequent observation after latency can execute the order.
func (s *strategy) observe(a Action) error {
	b := s.b
	active := s.live[:0]
	for _, t := range s.live {
		p, row := t.plan, t.attempt
		row.EndMS = b.now
		c, o := b.book.cycles[p.ID], b.active[p.ID]
		if c == nil {
			if o == nil {
				row.State = "unfilled"
				row.Reason = "entry_inactive"
			} else {
				active = append(active, t)
			}
			continue
		}
		if c.closed {
			net := new(big.Rat).Sub(&c.recovered, c.principal)
			net.Mul(net, b.book.holdings[c.spentAsset].price)
			row.ResultUSDT = decimal(net.Add(net, new(big.Rat).Mul(c.held, b.book.holdings[c.heldAsset].price)))
			row.State, row.Unit, row.Net = "closed", c.spentAsset, decimal(new(big.Rat).Sub(&c.recovered, c.principal))
			continue
		}
		row.State = "open"
		if row.Trigger != "" {
			if o == nil {
				row.Reason = "exit_unfilled"
			} else {
				active = append(active, t)
			}
			continue
		}
		mark := b.book.holdings[p.Asset].price
		direction := 1
		if p.Regime == "downtrend" {
			direction = -1
		}
		switch {
		case b.now >= p.AtMS+p.HoldMS:
			row.Trigger = "deadline"
		case a.Kind != "mark" || !strings.EqualFold(strings.TrimSpace(a.Asset), p.Asset):
		case direction*mark.Cmp(t.stop) <= 0:
			row.Trigger = "stop"
		case direction*mark.Cmp(t.target) >= 0:
			row.Trigger = "target"
		}
		if row.Trigger == "" {
			active = append(active, t)
			continue
		}
		if o != nil {
			if _, err := b.appendEvents([]Action{{ID: "__cancel_" + p.ID, Kind: "cancel", OrderID: p.ID, AtMS: b.now}}); err != nil {
				return err
			}
		}
		if b.risk.incidents["feed_lost"] || b.risk.incidents["unknown_order"] {
			row.Reason = "exit_suspended"
			continue
		}
		limit := multiple(fraction(mark, 10000-int64(direction)*p.ExitToleranceBps), b.rules[p.Asset].tick, direction > 0)
		s.reference["__exit_"+p.ID] = mark
		exit := Action{ID: "__exit_" + p.ID, Kind: "close", OrderID: p.ID, AtMS: b.now, Price: decimal(limit), TTLMS: p.TTLMS, LatencyMS: p.LatencyMS, FeeBps: p.FeeBps}
		if _, err := b.appendEvents([]Action{exit}); err != nil {
			row.Reason = err.Error()
			continue
		}
		active = append(active, t)
	}
	s.live = active
	return nil
}

type point struct {
	purchase bool
	at       int64
	plan     *Plan
	event    Action
}

func executeBacktest(in Backtest) (BacktestReport, error) {
	var zero BacktestReport
	if len(in.Plans) == 0 || len(in.Plans) > 10000 || len(in.Events) > 100000 {
		return zero, fmt.Errorf("expected 1 to 10000 plans and at most 100000 events")
	}
	b, err := newBroker(in.Initial, in.Markets, &in.Risk)
	if err != nil {
		return zero, err
	}
	s := strategy{b: b, reference: map[string]*big.Rat{}, sellAllowed: map[string]bool{}, report: BacktestReport{Attempts: make([]Attempt, 0, len(in.Plans))}}
	for _, raw := range in.SellAssets {
		asset := strings.ToUpper(strings.TrimSpace(raw))
		if b.rules[asset].tick == nil {
			return zero, fmt.Errorf("undeclared sell asset %q", raw)
		}
		s.sellAllowed[asset] = true
	}
	var points []point
	ids := map[string]bool{}
	var end int64
	for i, e := range in.Events {
		if e.AtMS < end || ids[e.ID] || strings.HasPrefix(e.ID, "__") {
			return zero, fmt.Errorf("invalid event sequence at %d", i)
		}
		switch e.Kind {
		case "buy", "sell", "close", "cancel":
			return zero, fmt.Errorf("strategy owns all orders")
		}
		ids[e.ID] = true
		end = e.AtMS
		points = append(points, point{at: e.AtMS, event: e})
	}
	for _, p := range in.Plans {
		if err := p.normalize(); err != nil {
			return zero, err
		}
		fee, err := number(p.FeeBps, true)
		if err != nil || fee.Cmp(big.NewRat(10000, 1)) >= 0 {
			return zero, fmt.Errorf("invalid fee for %s", p.ID)
		}
		if ids[p.ID] {
			return zero, fmt.Errorf("duplicate id %q", p.ID)
		}
		ids[p.ID] = true
		end = max(end, p.AtMS)
		points = append(points, point{at: p.AtMS, plan: &p, event: Action{ID: "__start_" + p.ID, AtMS: p.AtMS, Kind: "tick"}})
		for j, offset := range []int64{p.TTLMS, p.HoldMS} {
			prefix := []string{"__expiry_", "__deadline_"}[j]
			at := p.AtMS + offset
			points = append(points, point{at: at, event: Action{ID: prefix + p.ID, AtMS: at, Kind: "tick"}})
		}
	}
	var cmpDaily comparison
	if err := cmpDaily.init(in, b, &points); err != nil {
		return zero, err
	}
	// At equal times market observations precede new plans. A plan cannot
	// consume the liquidity that was already observed when it was made.
	slices.SortStableFunc(points, func(x, y point) int { return cmp.Compare(x.at, y.at) })
	s.end = end
	for _, pt := range points {
		if pt.at > end {
			break
		}
		if in.Model != nil && s.report.testStart == nil && pt.at >= in.Model.TestMS {
			s.report.testStart = new(big.Rat).Set(b.risk.gap)
		}
		if cmpDaily.date != "" && cmpDaily.date != utcDay(pt.at) {
			cmpDaily.snapshot(&s)
		}
		if _, err := b.appendEvents([]Action{pt.event}); err != nil {
			return zero, fmt.Errorf("%s: %w", pt.event.ID, err)
		}
		if err := s.observe(pt.event); err != nil {
			return zero, err
		}
		if pt.plan != nil {
			if err := s.enter(*pt.plan); err != nil {
				return zero, err
			}
		}
		if err := cmpDaily.record(&s, pt); err != nil {
			return zero, err
		}
	}
	cmpDaily.snapshot(&s)
	s.report.Broker = b.report()
	s.report.Alerts = alerts(s.report.Broker.Risk.Log)
	s.summarize()
	return s.report, nil
}
