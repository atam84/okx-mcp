package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/atam84/okx-mcp/sdk/go"
	"math"
	"math/big"
	"strconv"
	"strings"
)

const id = "backtest-expert"

type object = map[string]any
type rat = big.Rat

func dec(v float64) *rat   { x, _ := new(rat).SetString(strconv.FormatFloat(v, 'g', -1, 64)); return x }
func add(a, b *rat) *rat   { return new(rat).Add(a, b) }
func sub(a, b *rat) *rat   { return new(rat).Sub(a, b) }
func mul(a, b *rat) *rat   { return new(rat).Mul(a, b) }
func div(a, b *rat) *rat   { return new(rat).Quo(a, b) }
func value(a *rat) float64 { f, _ := a.Float64(); return f }
func floor(a *rat) int     { return int(new(big.Int).Quo(a.Num(), a.Denom()).Int64()) }

type params struct {
	market                                                       string
	trades, count                                                int
	years, rate, win, loss, dd, limit, fee, slip, funding, hours float64
	included, slipTested                                         bool
}

var invalid = errors.New("invalid backtest parameters")

func parse(d object) (params, error) {
	var p params
	p.market, _ = d["market"].(string)
	perp := p.market == "crypto-perp"
	if !perp && p.market != "crypto-spot" || perp && d["avg_holding_hours"] == nil || !perp && d["funding_rate_8h_pct"] != nil {
		return p, invalid
	}
	var ok bool
	if p.slipTested, ok = d["slippage_tested"].(bool); !ok {
		return p, invalid
	}
	if v, ok := d["costs_included"]; ok {
		flag, valid := v.(bool)
		if !valid {
			return p, invalid
		}
		p.included = flag
	}
	for key, target := range map[string]*int{"total_trades": &p.trades, "num_parameters": &p.count} {
		n, _ := d[key].(json.Number)
		v, e := n.Int64()
		if e != nil || v < 0 {
			return p, invalid
		}
		*target = int(v)
	}
	p.limit, p.fee, p.slip = 50, .1, .05
	if perp {
		p.fee, p.funding = .05, .01
	}
	for key, spec := range map[string]struct {
		dst      *float64
		max      float64
		optional bool
	}{
		"years_tested": {&p.years, 1000, false}, "win_rate": {&p.rate, 100, false}, "avg_win_pct": {&p.win, math.MaxFloat64, false}, "avg_loss_pct": {&p.loss, math.MaxFloat64, false}, "max_drawdown_pct": {&p.dd, 100, false},
		"max_acceptable_drawdown_pct": {&p.limit, 100, true}, "fee_pct": {&p.fee, 1, true}, "slippage_pct": {&p.slip, 5, true}, "funding_rate_8h_pct": {&p.funding, 1, true}, "avg_holding_hours": {&p.hours, 100000, true}} {
		raw, present := d[key]
		if spec.optional && (!present || raw == nil && key != "max_acceptable_drawdown_pct") {
			continue
		}
		n, _ := raw.(json.Number)
		v, e := n.Float64()
		if e != nil || v < 0 || v > spec.max {
			return p, invalid
		}
		*spec.dst = v
	}
	if p.rate > 0 && p.win > 0 && p.rate/100*p.win == 0 || p.rate < 100 && p.loss > 0 && (1-p.rate/100)*p.loss == 0 {
		return p, invalid
	}
	return p, nil
}
func scores(p params, profit, loss *rat) ([]object, int) {
	size := 20
	switch {
	case p.trades < 30:
		size = 0
	case p.trades < 100:
		size = 8 + int(float64(p.trades-30)/70*7)
	case p.trades < 200:
		size = 15 + int(float64(p.trades-100)/100*5)
	}
	scaled := sub(profit, loss)
	exp := 20
	switch {
	case scaled.Sign() <= 0:
		exp = 0
	case scaled.Cmp(dec(50)) < 0:
		exp = 5 + floor(div(scaled, dec(10)))
	case scaled.Cmp(dec(150)) < 0:
		exp = 10 + floor(mul(sub(scaled, dec(50)), dec(.08)))
	}
	risk := 0
	if p.dd < 50 {
		risk = min(12, int(12*(50-p.dd)/30))
		if scaled.Sign() > 0 {
			if profit.Cmp(mul(dec(3), loss)) >= 0 {
				risk += 8
			} else {
				risk += floor(div(mul(scaled, dec(4)), loss))
			}
		}
	}
	// Fractional years score like the original whole-year tiers: 5..9 -> 5..13, 10+ -> 15.
	robust := 0
	if p.years >= 5 {
		robust = 5 + int(2*(min(10, p.years)-5))
	}
	switch {
	case p.count <= 4:
		robust += 5
	case p.count <= 6:
		robust += 3
	case p.count == 7:
		robust++
	}
	execution := 0
	if p.slipTested {
		execution = 20
	}
	dims := []object{}
	for i, name := range []string{"Sample Size", "Expectancy", "Risk Management", "Robustness", "Execution Realism"} {
		dims = append(dims, object{"name": name, "max_score": 20, "score": []int{size, exp, risk, robust, execution}[i]})
	}
	return dims, size + exp + risk + robust + execution
}
func analyze(d object) (object, error) {
	p, err := parse(d)
	if err != nil {
		return nil, err
	}
	trading := mul(dec(2), add(dec(p.fee), dec(p.slip)))
	funding := div(mul(dec(p.funding), dec(p.hours)), dec(8))
	cost := add(trading, funding)
	rate, other := dec(p.rate), sub(dec(100), dec(p.rate))
	win, loss := dec(p.win), dec(p.loss)
	net := div(sub(mul(rate, win), mul(other, loss)), dec(100))
	// The displayed average is floored at zero. The actual expectancy is not.
	if !p.included {
		net = sub(net, cost)
		win = sub(win, cost)
		if win.Sign() < 0 {
			win = dec(0)
		}
		loss = add(loss, cost)
	}
	gate, stress := sub(net, div(cost, dec(2))), sub(net, cost)
	friction := object{"market": p.market, "fee_pct_per_side": p.fee, "slippage_pct_per_side": p.slip, "funding_rate_8h_pct": nil, "avg_holding_hours": d["avg_holding_hours"], "costs_included": p.included, "trading_cost_pct": value(trading), "funding_cost_pct": value(funding), "round_trip_cost_pct": value(cost), "net_avg_win_pct": value(win), "net_avg_loss_pct": value(loss), "net_expectancy": value(net), "stressed_expectancy": object{"1.5x": value(gate), "2x": value(stress)}}
	if p.market == "crypto-perp" {
		friction["funding_rate_8h_pct"] = p.funding
	}
	profit, paid := mul(rate, win), mul(other, loss)
	dims, total := scores(p, profit, paid)
	var factor any
	status := "FINITE"
	if paid.Sign() == 0 {
		status = "NO_LOSSES"
		if profit.Sign() == 0 {
			status = "UNDEFINED_ZERO_GROSS"
		}
	} else if v := value(div(profit, paid)); math.IsInf(v, 0) {
		status = "OVERFLOW"
	} else {
		factor = v
	}
	flags := []object{}
	flag := func(key, severity, msg string, args ...any) {
		flags = append(flags, object{"id": key, "severity": severity, "message": fmt.Sprintf(msg, args...)})
	}
	tooGood := p.rate > 90 && p.dd < 5
	if p.trades < 30 {
		flag("small_sample", "high", "Only %d trades — minimum 30 required for statistical confidence.", p.trades)
	}
	if !p.slipTested {
		flag("no_slippage_test", "high", "Slippage/friction not tested — results may not survive real-world execution.")
	}
	if p.dd >= 50 {
		dd := d["max_drawdown_pct"].(json.Number).String()
		if strings.ContainsAny(dd, ".eE") {
			dd = strconv.FormatFloat(p.dd, 'f', -1, 64)
			if !strings.Contains(dd, ".") {
				dd += ".0"
			}
		}
		flag("excessive_drawdown", "high", "Max drawdown %s%% meets or exceeds the 50%% hard ceiling — catastrophic risk.", dd)
	}
	if p.count >= 7 {
		flag("over_optimized", "medium", "%d parameters suggests over-optimization / curve-fitting risk.", p.count)
	}
	if p.years < 5 {
		flag("short_test_period", "medium", "Only %s years tested — may miss regime changes (minimum 5 recommended).", strconv.FormatFloat(p.years, 'f', -1, 64))
	}
	if net.Sign() < 0 {
		flag("negative_expectancy", "high", "Negative expectancy (%.3f%%) — strategy loses money on average.", value(net))
	}
	if tooGood {
		flag("too_good", "medium", "Results look too good — audit for look-ahead bias or data issues.")
	}
	if !p.included && dec(p.win).Cmp(cost) <= 0 {
		flag("cost_exceeds_avg_win", "high", "The average winner (%.6g%%) does not cover the round-trip cost (%.3f%%).", p.win, value(cost))
	}
	if gate.Sign() <= 0 {
		flag("friction_sensitive", "high", "Expectancy is %.3f%% per trade at 1.5x the modelled friction (%.3f%% per round trip): the edge does not survive realistic costs.", value(gate), value(cost))
	} else if stress.Sign() <= 0 {
		flag("thin_friction_margin", "medium", "Expectancy turns to %.3f%% per trade at 2x the modelled friction: little room for worse fills or higher funding.", value(stress))
	}
	reasons := []string{}
	exceeded := p.limit < 50 && p.dd > p.limit
	for _, r := range []struct {
		key     string
		applies bool
	}{
		{"profit_factor_overflow", status == "OVERFLOW"}, {"small_sample", p.trades < 30}, {"negative_expectancy", net.Sign() < 0}, {"zero_expectancy", net.Sign() == 0}, {"excessive_drawdown", p.dd >= 50}, {"risk_limit_exceeded", exceeded}, {"no_slippage_test", !p.slipTested}, {"short_test_period", p.years < 5}, {"too_good", tooGood}, {"friction_sensitive", gate.Sign() <= 0}} {
		if r.applies {
			reasons = append(reasons, r.key)
		}
	}
	verdict := "Abandon"
	if total >= 70 {
		verdict = "Deploy"
	} else if total >= 40 {
		verdict = "Refine"
	}
	decision := strings.ToUpper(verdict)
	switch {
	case p.trades < 30 || status == "OVERFLOW":
		decision = "NOT_EVALUABLE"
	case gate.Sign() <= 0 || p.dd >= 50:
		decision = "REJECT"
		verdict = "Abandon"
	case exceeded:
		decision = "RISK_LIMIT_EXCEEDED"
	case !p.slipTested || p.years < 5 || tooGood:
		decision = "VALIDATION_REQUIRED"
	}
	if len(reasons) > 0 && verdict == "Deploy" {
		verdict = "Refine"
	}
	inputs := object{"total_trades": p.trades, "win_rate": p.rate, "avg_win_pct": p.win, "avg_loss_pct": p.loss, "max_drawdown_pct": p.dd, "years_tested": p.years, "num_parameters": p.count, "slippage_tested": p.slipTested, "max_acceptable_drawdown_pct": p.limit}
	return object{"market": p.market, "crypto_friction": friction, "total_score": total, "quality_score": total, "decision": decision, "blocking_reasons": reasons, "verdict": verdict, "dimensions": dims, "red_flags": flags, "profit_factor": factor, "profit_factor_status": status, "expectancy": value(net), "inputs": inputs}, nil
}
func main() { plugin.Main(id, analyze) }
