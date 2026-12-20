// Command position-sizer returns a sizing report without placing orders.
package main

import (
	"fmt"

	"github.com/atam84/okx-mcp/sdk/go"
)

const id = "position-sizer"

func (q request) size(budget, risk, notional amount) (amount, []object, any) {
	v := q.values
	lot := v["lot_size"]
	riskSize := budget.div(risk).step(lot, false)
	size := riskSize
	limits := []object{}
	caps := map[string]amount{}
	for _, key := range []string{"max_position_pct", "available_margin"} {
		limit, ok := v[key]
		if !ok {
			continue
		}
		power := limit.mul(v["leverage"])
		if key == "max_position_pct" {
			power = limit.percentOf(v["account_size"])
		}
		capSize := power.div(notional).step(lot, false)
		caps[key] = capSize
		if capSize.cmp(size) < 0 {
			size = capSize
		}
		limits = append(limits, object{"type": key, "limit": limit.num(), "max_size": capSize.text()})
	}
	var binding any
	for _, c := range limits {
		key := c["type"].(string)
		match := caps[key].cmp(size) == 0 && size.cmp(riskSize) < 0
		c["binding"] = match
		if match {
			binding = key
		}
	}
	return size, limits, binding
}

func (q request) leverage(report object, notional amount) ([]string, []string) {
	v := q.values
	entry, stop, lev, mmr := v["entry"], v["stop"], v["leverage"], v["maint_margin_rate"]
	one := integer(1)
	tick := one.div(integer(100))
	margin := entry.div(lev)
	liq := entry.sub(margin).div(one.sub(mmr))
	if q.side == "short" {
		liq = entry.add(margin).div(one.add(mmr))
	}
	gap := entry.sub(stop).abs().add(mmr.mul(stop))
	maximum := entry.div(gap).step(tick, false).num()
	report["margin_required"] = notional.div(lev).money()
	report["max_leverage_before_stop"] = maximum
	report["estimated_liquidation_price"] = nil
	report["liquidation_distance_pct"] = nil
	var price float64
	if liq.r.Sign() > 0 {
		price = liq.step(tick, q.side == "long").num()
		report["estimated_liquidation_price"] = price
		report["liquidation_distance_pct"] = entry.sub(liq).abs().pct(entry)
	}
	reasons, warnings := []string{}, []string{}
	required := lev.mul(gap)
	if cmp := required.cmp(entry); cmp >= 0 {
		timing := "comes before"
		if cmp == 0 {
			timing = "reaches"
		}
		reasons = append(reasons, fmt.Sprintf("at %sx the estimated liquidation (%s) %s the stop (%s); use less than %sx", lev.text(), display(price), timing, stop.text(), display(maximum)))
	} else if required.mul(integer(2)).cmp(entry) > 0 {
		warnings = append(warnings, fmt.Sprintf("the estimated liquidation is close to the stop: %sx is over half of the %sx limit; slippage or funding could reach it first", lev.text(), display(maximum)))
	}
	if cap, ok := v["max_leverage"]; ok && lev.cmp(cap) > 0 {
		reasons = append(reasons, fmt.Sprintf("%sx exceeds the instrument's maximum (%sx)", lev.text(), cap.text()))
	}
	warnings = append(warnings, "the liquidation price is an isolated-margin estimate; check liqPx in get_positions once open")
	return reasons, warnings
}

func analyze(in object) (object, error) {
	q, err := validate(in)
	if err != nil {
		return nil, err
	}
	v := q.values
	capital, entry, stop := v["account_size"], v["entry"], v["stop"]
	lot, minimum, unit := v["lot_size"], v["min_size"], v["contract_value"]
	distance := entry.sub(stop).abs()
	budget := v["risk_pct"].percentOf(capital)
	fees := v["fee_pct"].percentOf(entry.add(stop)).mul(unit)
	risk := distance.mul(unit).add(fees)
	size, limits, binding := q.size(budget, risk, entry.mul(unit))
	notional := size.mul(unit).mul(entry)
	final := size.mul(risk)
	reasons, warnings := []string{}, []string{}
	if size.cmp(minimum) < 0 || size.r.Sign() == 0 {
		first := minimum.step(lot, true)
		if first.r.Sign() == 0 {
			first = lot
		}
		loss := first.mul(risk)
		reasons = append(reasons, fmt.Sprintf("the size (%s) is below the minimum order size (%s); the minimum would risk %.2f, %.2f%% of the account", size.text(), first.text(), loss.money(), loss.pct(capital)))
	}
	params := object{
		"account_size": capital.num(), "entry_price": entry.num(), "stop_price": stop.num(), "stop_source": q.stopSource,
		"risk_pct": v["risk_pct"].num(), "lot_size": lot.num(), "min_size": minimum.num(),
		"contract_value": nil, "fee_pct_per_side": v["fee_pct"].num(), "leverage": nil, "maint_margin_rate": nil,
	}
	report := object{
		"schema_version": "1.0", "mode": "crypto", "instrument": q.instrument, "market": q.market, "side": q.side,
		"parameters": params, "size": size.text(), "size_unit": "base", "base_quantity": size.mul(unit).text(),
		"risk_budget": budget.money(), "risk_per_unit": risk.num(), "stop_distance_pct": distance.pct(entry),
		"notional": notional.money(), "final_risk": final.money(), "final_risk_pct": final.pct(capital),
		"fees_in_risk": size.mul(fees).money(), "constraints_applied": limits, "binding_constraint": binding,
		"margin_required": notional.money(),
	}
	if q.market == "perpetual" {
		report["size_unit"] = "contracts"
		params["contract_value"] = unit.num()
		params["leverage"] = v["leverage"].num()
		params["maint_margin_rate"] = v["maint_margin_rate"].num()
		more, notes := q.leverage(report, notional)
		reasons = append(reasons, more...)
		warnings = notes
	}
	report["reasons"], report["warnings"] = reasons, warnings
	report["sizing_status"] = "NO_TRADE"
	if len(reasons) == 0 {
		report["sizing_status"] = "SIZED"
		action := "buy"
		if q.side == "short" {
			action = "sell"
		}
		report["order_template"] = object{
			"instrument": q.instrument, "side": action, "order_type": "limit", "size": size.text(),
			"price": entry.text(), "stop_loss_trigger_price": stop.text(),
			"note": "not sent: pass to okx-mcp place_order only after the pre-trade discipline gate returns GO; in long/short position mode add position_side",
		}
	}
	return report, nil
}
func main() { plugin.Main(id, analyze) }
