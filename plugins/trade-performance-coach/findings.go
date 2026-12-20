package main

import (
	"fmt"
	"maps"
	"math/big"
	"strings"
)

func evidence(m message, args ...any) message {
	c := maps.Clone(m)
	c["evidence"] = fmt.Sprintf(c["evidence"], args...)
	return c
}

func (r *record) process() []message {
	rows := []message{}
	switch r.plan["thesis_recorded_before_entry"] {
	case true:
		rows = append(rows, thesisMet)
	case false:
		rows = append(rows, thesisMissed)
	default:
		rows = append(rows, thesisUnclear)
	}
	if r.actual["entry_before_confirmation"] == true || r.plan["setup_confirmed"] == false {
		rows = append(rows, setupMissed)
	}
	regime := "unknown"
	if v, ok := r.plan["market_regime"]; ok {
		regime = strings.ToLower(str(v))
	}
	if r.actual["traded_against_regime"] == true || regime == "restrictive" || regime == "cash_priority" || regime == "cash-priority" || regime == "risk_off" && r.direction == "LONG" {
		rows = append(rows, evidence(regimeMissed, regime))
	} else if regime == "risk_off" && r.direction == "unknown" {
		rows = append(rows, evidence(regimeUnclear, regime))
	}
	switch r.gate {
	case "GO":
		rows = append(rows, gateMet)
	case "REVIEW_REQUIRED":
		rows = append(rows, gateReview)
	case "NO_GO", "NO_ACTIONABLE_ORDERS":
		rows = append(rows, evidence(gateMissed, r.gate))
	}
	switch r.breaker {
	case "TRADING_ALLOWED":
		rows = append(rows, breakerMet)
	case "COOLDOWN", "HALTED":
		rows = append(rows, evidence(breakerMissed, r.breaker))
	}
	if r.moved() {
		rows = append(rows, stopMissed)
	}
	return rows
}
func (r *record) execution() []message {
	entry := entryNormal
	if r.actual["entry_before_confirmation"] == true {
		entry = entryEarly
	}
	rows := []message{entry}
	if r.actual["stop_moved"] == true {
		stop := maps.Clone(stopChanged)
		if r.moved() {
			stop["severity"] = "critical"
			stop["finding"] = "Stop was moved without a documented pre-defined rule."
		}
		rows = append(rows, stop)
	}
	if r.actual["premature_exit"] == true {
		rows = append(rows, exitEarly)
	}
	return rows
}
func (r *record) notes() []message {
	rows := []message{}
	risk, limit := r.risk()
	if risk == nil || limit == nil {
		rows = append(rows, riskMissing)
	} else {
		m := riskWithin
		if risk.value.Cmp(new(big.Rat).Mul(limit.value, big.NewRat(5, 4))) > 0 {
			m = riskCritical
		} else if risk.value.Cmp(limit.value) > 0 {
			m = riskWarning
		}
		rows = append(rows, evidence(m, risk.text, limit.text))
	}
	heat, maxHeat := r.nums["actual.portfolio_heat_r"], r.nums["risk_plan.max_portfolio_heat_r"]
	if heat != nil && maxHeat != nil {
		if heat.value.Cmp(maxHeat.value) > 0 {
			rows = append(rows, evidence(heatOver, heat.text, maxHeat.text))
		} else if heat.value.Cmp(new(big.Rat).Mul(maxHeat.value, big.NewRat(9, 10))) > 0 {
			rows = append(rows, evidence(heatNear, heat.text, maxHeat.text))
		}
	}
	if r.losses >= 3 {
		note := evidence(lossesHigh, r.nums["monthly.consecutive_losses"].text)
		if r.losses == 3 {
			note["severity"] = "warning"
		}
		rows = append(rows, note)
	}
	lev, maxLev := r.nums["actual.leverage"], r.nums["risk_plan.max_leverage"]
	if lev != nil && maxLev != nil {
		m := leverageWithin
		if lev.value.Cmp(maxLev.value) > 0 {
			m = leverageOver
		}
		rows = append(rows, evidence(m, lev.text, maxLev.text))
	}
	if liq := r.nums["actual.liquidation_price"]; liq != nil {
		key := "actual.stop"
		if r.nums[key] == nil {
			key = "planned.stop"
		}
		stop := r.nums[key]
		if stop == nil || r.direction == "unknown" {
			return append(rows, liquidationUnknown)
		}
		m := liquidationBeyond
		cmp := liq.value.Cmp(stop.value)
		if r.direction == "LONG" && cmp >= 0 || r.direction == "SHORT" && cmp <= 0 {
			m = liquidationBefore
		}
		rows = append(rows, evidence(m, fmt.Sprintf("%s with actual.liquidation_price=%s, %s=%s", r.direction, liq.text, key, stop.text)))
	}
	return rows
}
