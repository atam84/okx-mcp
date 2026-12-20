package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

type object = map[string]any
type input struct {
	Record object `json:"record"`
}

type amount struct {
	value *big.Rat
	text  string
}

var numeric = regexp.MustCompile(`^([+-]?)([0-9]*)(?:\.([0-9]*))?(?:[Ee]([+-]?[0-9]+))?$`)

func parseAmount(v any) (*amount, error) {
	invalid := errors.New("expected finite nonnegative decimal")
	var s string
	switch x := v.(type) {
	case json.Number:
		s = x.String()
	case string:
		s = strings.TrimSpace(x)
	default:
		return nil, invalid
	}
	s = strings.ReplaceAll(s, "_", "")
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 {
		return nil, invalid
	}
	m := numeric.FindStringSubmatch(s)
	if m == nil {
		return nil, invalid
	}
	digits := strings.TrimLeft(m[2]+m[3], "0")
	if f == 0 && digits != "" {
		return nil, invalid
	}
	if digits == "" {
		digits = "0"
	}
	exp := 0
	if m[4] != "" {
		exp, err = strconv.Atoi(m[4])
		if err != nil || exp > 1_000_000 || exp < -1_000_000 {
			return nil, invalid
		}
	}
	exp -= len(m[3])
	power := exp + len(digits) - 1
	var text string
	switch {
	case exp > 0 || power < -6:
		text = digits[:1]
		if len(digits) > 1 {
			text += "." + digits[1:]
		}
		text += fmt.Sprintf("e%+d", power)
	case exp == 0:
		text = digits
	case power >= 0:
		text = digits[:power+1] + "." + digits[power+1:]
	default:
		text = "0." + strings.Repeat("0", -power-1) + digits
	}
	if m[1] == "-" {
		text = "-" + text
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil, invalid
	}
	return &amount{r, text}, nil
}

func section(row object, key string) object { x, _ := row[key].(object); return x }
func str(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
func token(v any) string { return strings.ToUpper(strings.TrimSpace(str(v))) }

type record struct {
	raw, plan, actual                  object
	reviewID, direction, gate, breaker string
	showDirection                      bool
	nums                               map[string]*amount
	losses                             int
}

func readRecord(row object) (*record, error) {
	r := &record{raw: row, plan: section(row, "planned"), actual: section(row, "actual"), nums: map[string]*amount{}}
	key := row["review_id"]
	if key == nil || key == "" {
		key = row["trade_id"]
	}
	name, ok := key.(string)
	if !ok || strings.TrimSpace(name) == "" {
		return nil, errors.New("missing identifier")
	}
	r.reviewID = name
	for _, k := range []string{"planned", "actual", "monthly", "risk_plan", "journal", "postmortem", "summary"} {
		if row[k] != nil && section(row, k) == nil {
			return nil, errors.New("invalid section")
		}
	}
	for _, part := range []object{row, r.plan, r.actual} {
		if part["direction"] != nil {
			d := token(part["direction"])
			if d != "LONG" && d != "SHORT" || r.direction != "" && r.direction != d {
				return nil, errors.New("invalid direction")
			}
			r.direction = d
		}
	}
	swap := strings.HasSuffix(strings.ToUpper(str(row["ticker"])), "-SWAP")
	r.showDirection = swap || r.direction != ""
	if r.direction == "" {
		if swap {
			r.direction = "unknown"
		} else {
			r.direction = "LONG"
		}
	}
	r.gate = token(r.plan["pre_trade_gate"])
	r.breaker = token(r.plan["circuit_breaker"])
	if r.plan["pre_trade_gate"] != nil {
		switch r.gate {
		case "GO", "NO_GO", "NO_ACTIONABLE_ORDERS", "REVIEW_REQUIRED":
		default:
			return nil, errors.New("unknown gate")
		}
	}
	if r.plan["circuit_breaker"] != nil {
		switch r.breaker {
		case "TRADING_ALLOWED", "COOLDOWN", "HALTED":
		default:
			return nil, errors.New("unknown breaker")
		}
	}
	for key, fields := range map[string][]string{
		"planned": {"thesis_recorded_before_entry", "setup_confirmed"},
		"actual":  {"entry_before_confirmation", "traded_against_regime", "stop_moved", "stop_move_planned", "premature_exit", "hesitated"},
	} {
		for _, field := range fields {
			v := section(row, key)[field]
			if _, ok := v.(bool); v != nil && !ok {
				return nil, errors.New("invalid boolean")
			}
		}
	}
	for _, path := range []string{"planned.risk_r", "actual.risk_r", "risk_plan.max_risk_per_trade_r", "actual.portfolio_heat_r", "risk_plan.max_portfolio_heat_r", "monthly.consecutive_losses", "actual.leverage", "risk_plan.max_leverage", "actual.liquidation_price", "actual.stop", "planned.stop"} {
		key, field, _ := strings.Cut(path, ".")
		v := section(row, key)[field]
		if v == nil {
			continue
		}
		a, err := parseAmount(v)
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(field, "leverage") && a.value.Cmp(big.NewRat(1, 1)) < 0 {
			return nil, errors.New("invalid leverage")
		}
		if field == "consecutive_losses" {
			if !a.value.IsInt() {
				return nil, errors.New("invalid loss count")
			}
			r.losses = 4
			if a.value.Cmp(big.NewRat(4, 1)) < 0 {
				r.losses = int(a.value.Num().Int64())
			}
		}
		r.nums[path] = a
	}
	return r, nil
}

func (r *record) risk() (*amount, *amount) {
	ref := r.nums["risk_plan.max_risk_per_trade_r"]
	if ref == nil {
		ref = r.nums["planned.risk_r"]
	}
	return r.nums["actual.risk_r"], ref
}
func (r *record) moved() bool {
	return r.actual["stop_moved"] == true && r.actual["stop_move_planned"] != true
}
