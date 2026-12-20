package main

import (
	"encoding/json"
	"errors"
	"github.com/atam84/okx-mcp/sdk/go"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const id = "weekly-performance-digest"

type object = map[string]any
type input struct {
	Theses []object `json:"theses"`
}

var invalid = errors.New("invalid closed trade")
var currency = regexp.MustCompile("^[A-Za-z0-9]+$")
var spot = regexp.MustCompile("^[A-Z0-9]{1,15}-(USDT|USDC|USD|BTC|ETH|OKB|EUR|DAI)$")

func sub(m object, k string) object { v, _ := m[k].(object); return v }
func upper(v any) string            { s, _ := v.(string); return strings.ToUpper(s) }
func date(v any) (time.Time, error) {
	s, _ := v.(string)
	s = strings.Replace(strings.TrimSpace(s), " ", "T", 1)
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05", "2006-01-02T15:04", time.DateOnly} {
		if d, e := time.Parse(layout, s); e == nil && d.Year() > 0 {
			return d.Truncate(time.Microsecond), nil
		}
	}
	return time.Time{}, invalid
}

// Reconstruct the decimal representation used by the Python bridge.
func decimal(v json.Number) *big.Rat {
	s := v.String()
	if strings.ContainsAny(s, ".Ee") {
		f, _ := v.Float64()
		s = strconv.FormatFloat(f, 'g', -1, 64)
	}
	r, _ := new(big.Rat).SetString(s)
	return r
}
func roundEven(x *big.Rat, scale int64) float64 {
	n := new(big.Int).Mul(x.Num(), big.NewInt(scale))
	q, r := new(big.Int).QuoRem(n, x.Denom(), new(big.Int))
	cmp := r.Abs(r).Lsh(r, 1).Cmp(x.Denom())
	if cmp > 0 || cmp == 0 && q.Bit(0) == 1 {
		q.Add(q, big.NewInt(int64(x.Sign())))
	}
	v, _ := new(big.Rat).SetFrac(q, big.NewInt(scale)).Float64()
	return v
}
func fraction(n int) *big.Rat { return big.NewRat(int64(n), 1) }

type trade struct {
	pnl, pct                 *big.Rat
	days, hours, r, mae, mfe *float64
	unit                     string
}

func read(row object, seen map[string]bool) (trade, error) {
	var t trade
	if v, ok := row["status"]; ok && v != "CLOSED" {
		return t, invalid
	}
	if v, ok := row["thesis_id"]; ok {
		s, _ := v.(string)
		if strings.TrimSpace(s) == "" || seen[s] {
			return t, invalid
		}
		seen[s] = true
	}
	values := map[string]*big.Rat{}
	for section, fields := range map[string][]string{
		"outcome":  {"pnl_dollars", "pnl_pct", "holding_days", "mae_pct", "mfe_pct"},
		"position": {"quantity", "multiplier", "shares"}, "entry": {"actual_price"}, "exit": {"stop_loss"}} {
		m := sub(row, section)
		if row[section] != nil && m == nil {
			return t, invalid
		}
		for _, key := range fields {
			if m[key] == nil {
				continue
			}
			v, ok := m[key].(json.Number)
			if !ok {
				return t, invalid
			}
			f, err := v.Float64()
			if err != nil || section == "position" && f <= 0 {
				return t, invalid
			}
			values[key] = decimal(v)
			switch key {
			case "holding_days":
				if f < 0 || f != math.Trunc(f) {
					return t, invalid
				}
				t.days = &f
			case "mae_pct":
				f = math.Min(f, 0)
				t.mae = &f
			case "mfe_pct":
				f = math.Max(f, 0)
				t.mfe = &f
			}
		}
	}
	t.pnl, t.pct = values["pnl_dollars"], values["pnl_pct"]
	if t.pnl == nil {
		return t, invalid
	}
	var times []time.Time
	for _, k := range []string{"entry", "exit"} {
		if v := sub(row, k)["actual_date"]; v != nil {
			d, e := date(v)
			if e != nil {
				return t, e
			}
			times = append(times, d)
		}
	}
	if len(times) == 2 {
		delta := times[1].UnixMicro() - times[0].UnixMicro()
		if delta < 0 {
			return t, invalid
		}
		h := roundEven(new(big.Rat).SetFloat64(float64(delta)/1e6/3600), 100)
		t.hours = &h
		if t.days == nil {
			d := float64(delta / 86400000000)
			t.days = &d
		}
	}
	p := sub(row, "position")
	contract := p["asset_type"] == "futures" || p["asset_type"] == "perpetual" || p["quantity_unit"] == "contracts"
	unit := sub(row, "outcome")["pnl_currency"]
	spec := sub(p, "contract_spec")["currency"]
	for _, v := range []any{unit, spec} {
		s, _ := v.(string)
		if v != nil && (!currency.MatchString(s) || upper(v) == "MIXED") {
			return t, invalid
		}
	}
	t.unit = upper(unit)
	if t.unit == "" {
		origin := sub(row, "origin")
		if contract {
			t.unit = upper(spec)
		} else if match := spot.FindStringSubmatch(upper(row["ticker"])); match != nil && !(origin["skill"] == "crypto" && sub(origin, "raw_provenance")["asset_type"] == "perpetual") {
			t.unit = match[1]
		}
		if t.unit == "" {
			t.unit = "USD"
		}
	}
	entry, stop := values["actual_price"], values["stop_loss"]
	if entry == nil || stop == nil {
		return t, nil
	}
	risk := new(big.Rat).Sub(entry, stop)
	size := values["shares"]
	if contract {
		size = values["quantity"]
		if values["multiplier"] == nil {
			return t, nil
		}
		risk.Mul(risk, values["multiplier"])
		switch p["direction"] {
		case "SHORT":
			risk.Neg(risk)
		case "LONG":
		default:
			return t, nil
		}
	}
	if size != nil && risk.Sign() > 0 {
		risk.Mul(risk, size)
		v := roundEven(risk.Quo(t.pnl, risk), 10000)
		if math.IsInf(v, 0) {
			return t, invalid
		}
		t.r = &v
	}
	return t, nil
}

type series struct {
	n            int
	sum, squares big.Rat
}

func (s *series) add(v *float64) {
	if v == nil {
		return
	}
	x := new(big.Rat).SetFloat64(*v)
	s.n++
	s.sum.Add(&s.sum, x)
	s.squares.Add(&s.squares, x.Mul(x, x))
}
func (s *series) avg(scale int64) any {
	if s.n == 0 {
		return nil
	}
	v, _ := new(big.Rat).Quo(&s.sum, fraction(s.n)).Float64()
	return roundEven(new(big.Rat).SetFloat64(v), scale)
}
func (s *series) stdev() any {
	if s.n == 0 {
		return nil
	}
	if s.n == 1 {
		return 0.0
	}
	x := new(big.Rat).Mul(&s.sum, &s.sum)
	x.Sub(&s.squares, x.Quo(x, fraction(s.n)))
	x.Quo(x, fraction(s.n-1))
	variance := new(big.Float).SetPrec(160).SetRat(x)
	v, _ := variance.Sqrt(variance).Float64()
	return roundEven(new(big.Rat).SetFloat64(v), 10000)
}

type group struct {
	n           int
	sum         big.Rat
	largest     *big.Rat
	days, hours series
}

func (g *group) add(t trade) {
	g.n++
	g.sum.Add(&g.sum, t.pnl)
	if g.largest == nil || t.pnl.Cmp(g.largest) == t.pnl.Sign() {
		g.largest = t.pnl
	}
	g.days.add(t.days)
	g.hours.add(t.hours)
}
func analyze(in input) (object, error) {
	if in.Theses == nil {
		return nil, invalid
	}
	seen := map[string]bool{}
	units := map[string]*group{}
	var win, loss group
	var r, mae, mfe series
	var total, pct big.Rat
	complete := true
	for _, row := range in.Theses {
		t, err := read(row, seen)
		if err != nil {
			return nil, err
		}
		total.Add(&total, t.pnl)
		if t.pct == nil {
			complete = false
		} else {
			pct.Add(&pct, t.pct)
		}
		if units[t.unit] == nil {
			units[t.unit] = new(group)
		}
		g := units[t.unit]
		g.n++
		g.sum.Add(&g.sum, t.pnl)
		if t.pnl.Sign() > 0 {
			win.add(t)
		} else if t.pnl.Sign() < 0 {
			loss.add(t)
		}
		r.add(t.r)
		mae.add(t.mae)
		mfe.add(t.mfe)
	}
	by := object{}
	currency := "USD"
	for name, g := range units {
		currency = name
		by[name] = object{"total_trades": g.n, "total_realized_pnl": roundEven(&g.sum, 100)}
	}
	if len(units) > 1 {
		currency = "MIXED"
	}
	n := len(in.Theses)
	summary := object{"total_trades": n, "winners": win.n, "losers": loss.n, "breakeven": n - win.n - loss.n, "win_rate": 0.0, "expectancy": 0.0, "profit_factor": nil, "total_realized_pnl": roundEven(&total, 100), "total_realized_pnl_pct": nil, "pnl_currency": currency, "by_currency": by}
	if n > 0 {
		summary["win_rate"] = roundEven(big.NewRat(int64(win.n), int64(n)), 10000)
		summary["expectancy"] = roundEven(new(big.Rat).Quo(&total, fraction(n)), 100)
	}
	if complete {
		summary["total_realized_pnl_pct"] = roundEven(&pct, 10000)
	}
	if loss.n > 0 {
		summary["profit_factor"] = roundEven(new(big.Rat).Quo(&win.sum, new(big.Rat).Neg(&loss.sum)), 10000)
	}
	metrics := object{"r_multiple_avg": r.avg(10000), "r_multiple_stdev": r.stdev(), "avg_mae_pct": mae.avg(10000), "avg_mfe_pct": mfe.avg(10000)}
	for k, g := range map[string]*group{"winner": &win, "loser": &loss} {
		metrics["avg_"+k] = nil
		metrics["largest_"+k] = nil
		if g.n > 0 {
			metrics["avg_"+k] = roundEven(new(big.Rat).Quo(&g.sum, fraction(g.n)), 100)
			metrics["largest_"+k] = roundEven(g.largest, 100)
		}
		metrics["avg_holding_days_"+k+"s"] = g.days.avg(10)
		metrics["avg_holding_hours_"+k+"s"] = g.hours.avg(10)
	}
	return object{"summary": summary, "metrics": metrics}, nil
}
func main() { plugin.Main(id, analyze) }
