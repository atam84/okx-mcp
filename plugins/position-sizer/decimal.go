package main

import (
	"encoding/json"
	"math/big"
	"strconv"
	"strings"
)

// Amounts stay rational until the lot floor or the final display rounding.
// Arithmetic always allocates its result so input values can be reused.
type amount struct{ r *big.Rat }

func integer(n int64) amount { return amount{big.NewRat(n, 1)} }
func parse(v any) (amount, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return amount{}, false
	}
	f, err := n.Float64()
	if err != nil {
		return amount{}, false
	}
	r, ok := new(big.Rat).SetString(strconv.FormatFloat(f, 'g', -1, 64))
	return amount{r}, ok
}
func (a amount) add(b amount) amount       { return amount{new(big.Rat).Add(a.r, b.r)} }
func (a amount) sub(b amount) amount       { return amount{new(big.Rat).Sub(a.r, b.r)} }
func (a amount) mul(b amount) amount       { return amount{new(big.Rat).Mul(a.r, b.r)} }
func (a amount) div(b amount) amount       { return amount{new(big.Rat).Quo(a.r, b.r)} }
func (a amount) abs() amount               { return amount{new(big.Rat).Abs(a.r)} }
func (a amount) cmp(b amount) int          { return a.r.Cmp(b.r) }
func (a amount) num() float64              { v, _ := a.r.Float64(); return v }
func (a amount) percentOf(b amount) amount { return a.mul(b).div(integer(100)) }
func (a amount) pct(b amount) float64      { return a.mul(integer(100)).div(b).money() }

// All quantities rounded to a tick or a lot here are nonnegative.
func (a amount) step(unit amount, up bool) amount {
	ratio := a.div(unit).r
	n, rem := new(big.Int).QuoRem(ratio.Num(), ratio.Denom(), new(big.Int))
	if up && rem.Sign() != 0 {
		n.Add(n, big.NewInt(1))
	}
	return unit.mul(amount{new(big.Rat).SetInt(n)})
}
func (a amount) money() float64 {
	// Rat.FloatString rounds ties away from zero.
	n, _ := strconv.ParseFloat(a.r.FloatString(2), 64)
	return n
}
func (a amount) text() string {
	// Prices and quantities are finite decimals. Denominator bit length is
	// an upper bound on required places for a product of powers of 2 and 5.
	s := a.r.FloatString(a.r.Denom().BitLen())
	return strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
}
func display(v float64) string {
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}
