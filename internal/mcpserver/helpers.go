package mcpserver

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"

	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

var spotUSDTPair = regexp.MustCompile(`^[A-Z0-9]{1,30}-USDT$`)

// Use bounded plain decimals for both thresholds and exchange fields. Rat.SetString
// alone would also accept fractions and exponents.
func marketDecimal(text string) *big.Rat {
	if !decimalPattern.MatchString(text) {
		return nil
	}
	return decimal(okx.Text(text))
}

// decimal parses a signed decimal; it returns nil for empty or invalid text.
func decimal(t okx.Text) *big.Rat {
	s := strings.TrimSpace(string(t))
	if s == "" {
		return nil
	}
	n, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil
	}
	return n
}

// positiveText keeps a value only when it is a number above zero: OKX sends
// "" or "0" for prices an order does not have.
func positiveText(t okx.Text) string {
	if n := decimal(t); n != nil && n.Sign() > 0 {
		return strings.TrimSpace(string(t))
	}
	return ""
}

// orderPrice keeps a TP/SL order price, where "-1" means market.
func orderPrice(t okx.Text) string {
	if strings.TrimSpace(string(t)) == "-1" {
		return "-1"
	}
	return positiveText(t)
}

func nonZeroText(t okx.Text) string {
	if n := decimal(t); n != nil && n.Sign() != 0 {
		return strings.TrimSpace(string(t))
	}
	return ""
}

func firstPositive(values ...*big.Rat) *big.Rat {
	for _, v := range values {
		if v != nil && v.Sign() > 0 {
			return v
		}
	}
	return nil
}

func isTrue(t okx.Text) bool { return strings.EqualFold(strings.TrimSpace(string(t)), "true") }

// pctChangeRat is (value - base) / base * 100.
func pctChangeRat(value, base *big.Rat) *big.Rat {
	diff := new(big.Rat).Sub(value, base)
	return diff.Quo(diff.Mul(diff, big.NewRat(100, 1)), base)
}

func pctChange(value, base *big.Rat) *string { return fixed(pctChangeRat(value, base), 2) }

func pct(part, whole *big.Rat) *string {
	p := new(big.Rat).Quo(new(big.Rat).Mul(part, big.NewRat(100, 1)), whole)
	return fixed(p, 2)
}

func scaled(n, factor *big.Rat) *string { return fixed(new(big.Rat).Mul(n, factor), 2) }

// Preserve the sign of very small gains and losses even when they would
// round to zero at the normal output precision.
func preciseDecimal(x *big.Rat) string {
	s := portfolio.FormatDecimal(x, 20)
	if s == "0" && x.Sign() != 0 {
		return portfolio.FormatDecimal(x, len(x.Denom().String())+1)
	}
	return s
}

func fixed(n *big.Rat, places int) *string {
	s := portfolio.FormatDecimal(n, places)
	return &s
}

func rate(n *big.Rat) *string {
	s := portfolio.FormatRate(n)
	return &s
}

func amount(n *big.Rat) *string { return fixed(n, 8) }

func millisToRFC3339(t okx.Text) string {
	ms, err := strconv.ParseInt(strings.TrimSpace(string(t)), 10, 64)
	if err != nil || ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

func mul(values ...*big.Rat) *big.Rat {
	out := big.NewRat(1, 1)
	for _, v := range values {
		if v == nil {
			return nil
		}
		out.Mul(out, v)
	}
	return out
}

// Size units of orders and trades.
const (
	unitBase      = "base"
	unitQuote     = "quote"
	unitContracts = "contracts"
)

// notionalUSDT values size at price in USDT. For Spot and margin the size is
// in the base asset, or in the quote asset when unit is "quote"; for linear
// derivatives it is in contracts of ctVal base units, priced in the
// settlement asset. Inverse contracts and options are not valued.
func notionalUSDT(g portfolio.Graph, inst okx.Instrument, size, price *big.Rat, unit string) *big.Rat {
	if size == nil {
		return nil
	}
	switch inst.InstType {
	case okx.InstSpot, okx.InstMargin:
		quoteRate, _, ok := g.QuoteRate(inst.QuoteCcy)
		if !ok {
			return nil
		}
		if unit == unitQuote {
			return mul(size, quoteRate)
		}
		return mul(size, price, quoteRate)
	case okx.InstSwap, okx.InstFutures:
		if inst.CtType != "linear" {
			return nil
		}
		settleRate, _, ok := g.QuoteRate(inst.SettleCcy)
		if !ok {
			return nil
		}
		return mul(size, decimal(inst.CtVal), price, settleRate)
	}
	return nil
}

// instTypeOf infers the instrument type from an OKX instrument ID: BTC-USDT
// is Spot, BTC-USDT-SWAP a perpetual, BTC-USDT-250808 an expiry future and
// BTC-USD-250808-100000-C an option.
func instTypeOf(instID string) string {
	parts := strings.Split(instID, "-")
	switch {
	case len(parts) == 3 && parts[2] == "SWAP":
		return okx.InstSwap
	case len(parts) == 3:
		return okx.InstFutures
	case len(parts) == 5:
		return okx.InstOption
	}
	return okx.InstSpot
}

// baseQuote splits a Spot instrument ID such as BTC-USDT.
func baseQuote(instID string) (string, string) {
	base, quote, _ := strings.Cut(instID, "-")
	if i := strings.Index(quote, "-"); i >= 0 {
		quote = quote[:i]
	}
	return base, quote
}
