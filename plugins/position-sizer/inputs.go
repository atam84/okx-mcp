package main

import (
	"errors"
	"regexp"
	"strings"
)

type object = map[string]any

var instrumentID = regexp.MustCompile(`^[A-Z0-9]{1,20}-[A-Z0-9]{1,20}(-SWAP)?$`)

type request struct {
	instrument, side, market, stopSource string
	values                               map[string]amount
}

func validate(in object) (request, error) {
	var q request
	instrument, _ := in["instrument"].(string)
	q.instrument = strings.ToUpper(strings.TrimSpace(instrument))
	side, _ := in["side"].(string)
	q.side = strings.ToLower(strings.TrimSpace(side))
	if !instrumentID.MatchString(q.instrument) || (q.side != "long" && q.side != "short") {
		return q, errors.New("invalid instrument or side")
	}
	one := integer(1)
	fee := one.div(integer(10))
	q.market = "spot"
	if strings.HasSuffix(q.instrument, "-SWAP") {
		if !strings.HasSuffix(q.instrument, "-USDT-SWAP") && !strings.HasSuffix(q.instrument, "-USDC-SWAP") || in["contract_value"] == nil {
			return q, errors.New("expected linear contract and contract value")
		}
		q.market = "perpetual"
		fee = one.div(integer(20))
	} else if q.side != "long" || in["contract_value"] != nil || in["max_leverage"] != nil {
		return q, errors.New("invalid spot parameters")
	}

	v := map[string]amount{"risk_pct": one, "atr_multiplier": integer(2), "fee_pct": fee, "leverage": one, "maint_margin_rate": one.div(integer(100)), "contract_value": one}
	q.values = v
	for k, raw := range in {
		nonnegative := false
		switch k {
		case "instrument", "side":
			continue
		case "account_size", "entry", "lot_size", "risk_pct", "atr_multiplier", "leverage":
		case "stop", "atr", "contract_value", "max_leverage", "max_position_pct":
			if raw == nil {
				continue
			}
		case "min_size", "fee_pct", "available_margin", "maint_margin_rate":
			if raw == nil {
				continue
			}
			nonnegative = true
		default:
			return q, errors.New("unknown field")
		}
		a, ok := parse(raw)
		if !ok || a.r.Sign() < 0 || !nonnegative && a.r.Sign() == 0 {
			return q, errors.New("invalid value for " + k)
		}
		v[k] = a
	}
	if v["entry"].r == nil || v["lot_size"].r == nil || v["account_size"].r == nil {
		return q, errors.New("missing size parameters")
	}
	if v["min_size"].r == nil {
		v["min_size"] = v["lot_size"]
	}
	if v["risk_pct"].cmp(integer(10)) > 0 || v["fee_pct"].cmp(integer(5)) >= 0 || v["maint_margin_rate"].mul(integer(2)).cmp(one) >= 0 || q.market == "spot" && v["leverage"].cmp(one) != 0 {
		return q, errors.New("invalid risk, rate or leverage")
	}
	if (v["stop"].r == nil) == (v["atr"].r == nil) {
		return q, errors.New("expected stop or ATR")
	}
	q.stopSource = "given"
	if v["atr"].r != nil {
		distance := v["atr"].mul(v["atr_multiplier"])
		q.stopSource = "atr"
		if q.side == "long" {
			v["stop"] = v["entry"].sub(distance)
		} else {
			v["stop"] = v["entry"].add(distance)
		}
	}
	if v["stop"].r.Sign() <= 0 || q.side == "long" && v["stop"].cmp(v["entry"]) >= 0 || q.side == "short" && v["stop"].cmp(v["entry"]) <= 0 {
		return q, errors.New("invalid stop")
	}
	return q, nil
}
