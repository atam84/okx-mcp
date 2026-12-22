// Command plan-builder computes the risk plan object that okx-mcp requires
// for a new entry, with the same loss estimate as the server. It never
// contacts OKX and never places an order.
package main

import (
	"math/big"
	"regexp"
	"strings"

	"github.com/atam84/okx-mcp/sdk/go"
)

const id = "plan-builder"

type input struct {
	Kind         string `json:"kind"`
	Side         string `json:"side"`
	Instrument   string `json:"instrument"`
	Price        string `json:"price"`
	Size         string `json:"size"`
	LotSize      string `json:"lot_size"`
	TickSize     string `json:"tick_size"`
	MinSize      string `json:"min_size"`
	Contract     string `json:"contract_value"`
	QuoteRate    string `json:"quote_rate_usdt"`
	Invalidation string `json:"invalidation_price"`
	StopOrder    string `json:"stop_order_price"`
	DistancePct  string `json:"exit_buy_distance_pct"`
	CostBps      *int   `json:"cost_bps"`
	MaxRisk      string `json:"max_risk_usdt"`
	Reason       string `json:"reason"`
}

// plan matches the plan object of place_order and place_trigger_order.
type plan struct {
	Reason       string `json:"reason"`
	MaxSize      string `json:"max_size"`
	Invalidation string `json:"invalidation_price"`
	CostBps      int    `json:"cost_bps"`
	Budget       string `json:"budget_usdt"`
}

type output struct {
	Status        string   `json:"status"`
	Kind          string   `json:"kind"`
	Side          string   `json:"side"`
	Instrument    string   `json:"instrument,omitempty"`
	Size          string   `json:"size"`
	ValueUSDT     string   `json:"value_usdt"`
	EstimatedLoss string   `json:"estimated_loss_usdt"`
	CapUSDT       string   `json:"cap_usdt"`
	Plan          *plan    `json:"plan"`
	Reasons       []string `json:"reasons"`
}

const (
	defaultCost     = 30 // 0.1% fee per side plus a 0.1% slippage allowance
	defaultRisk     = "5"
	defaultDistance = "15"
)

var (
	decimalText = regexp.MustCompile(`^[0-9]{1,20}(\.[0-9]{1,20})?$`)
	cent        = big.NewRat(1, 100)
)

func positive(field, text, fallback string) (*big.Rat, error) {
	t := strings.TrimSpace(text)
	if t == "" {
		t = fallback
	}
	if t == "" {
		return nil, plugin.Invalid("required", "%s", field)
	}
	r, ok := new(big.Rat).SetString(t)
	if !decimalText.MatchString(t) || !ok || r.Sign() <= 0 {
		return nil, plugin.Invalid("positive_decimal_string", "%s", field)
	}
	return r, nil
}

// floor returns the largest multiple of step not above x (x >= 0).
func floor(x, step *big.Rat) *big.Rat {
	q := new(big.Rat).Quo(x, step)
	n := new(big.Int).Quo(q.Num(), q.Denom())
	return new(big.Rat).Mul(new(big.Rat).SetInt(n), step)
}

func ceil(x, step *big.Rat) *big.Rat {
	f := floor(x, step)
	if f.Cmp(x) < 0 {
		f.Add(f, step)
	}
	return f
}

func aligned(x, step *big.Rat) bool { return floor(x, step).Cmp(x) == 0 }

// text prints an exact decimal without trailing zeros.
func text(x *big.Rat) string {
	s := x.FloatString(40)
	s = strings.TrimRight(s, "0")
	return strings.TrimSuffix(s, ".")
}

func analyze(in input) (output, error) {
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	side := strings.ToLower(strings.TrimSpace(in.Side))
	switch {
	case kind != "entry" && kind != "exit_buy":
		return output{}, plugin.Invalid("unknown_kind", "kind")
	case kind == "exit_buy" && side != "" && side != "buy":
		return output{}, plugin.Invalid("exit_buy_is_a_buy", "side")
	case side == "":
		side = "buy"
	case side != "buy" && side != "sell":
		return output{}, plugin.Invalid("unknown_side", "side")
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" || len(reason) > 500 {
		return output{}, plugin.Invalid("reason_1_to_500_bytes", "reason")
	}
	if len(in.Instrument) > 64 {
		return output{}, plugin.Invalid("too_long", "instrument")
	}
	cost := defaultCost
	if in.CostBps != nil {
		cost = *in.CostBps
	}
	if cost < 1 || cost >= 10000 {
		return output{}, plugin.Invalid("cost_bps_1_to_9999", "cost_bps")
	}
	var err error
	values := map[string]*big.Rat{}
	for _, f := range []struct{ field, text, fallback string }{
		{"price", in.Price, ""}, {"size", in.Size, ""}, {"lot_size", in.LotSize, ""}, {"tick_size", in.TickSize, ""},
		{"contract_value", in.Contract, "1"}, {"quote_rate_usdt", in.QuoteRate, "1"}, {"max_risk_usdt", in.MaxRisk, defaultRisk},
	} {
		if values[f.field], err = positive(f.field, f.text, f.fallback); err != nil {
			return output{}, err
		}
	}
	price, size, lot, tick := values["price"], values["size"], values["lot_size"], values["tick_size"]
	unit := new(big.Rat).Mul(values["contract_value"], values["quote_rate_usdt"])
	limit := values["max_risk_usdt"]
	if !aligned(size, lot) {
		return output{}, plugin.Invalid("not_lot_aligned", "size")
	}
	if !aligned(price, tick) {
		return output{}, plugin.Invalid("not_tick_aligned", "price")
	}
	var minSize *big.Rat
	if strings.TrimSpace(in.MinSize) != "" {
		if minSize, err = positive("min_size", in.MinSize, ""); err != nil {
			return output{}, err
		}
	}

	var inv *big.Rat
	if kind == "entry" {
		if inv, err = positive("invalidation_price", in.Invalidation, ""); err != nil {
			return output{}, err
		}
		if !aligned(inv, tick) {
			return output{}, plugin.Invalid("not_tick_aligned", "invalidation_price")
		}
		if side == "buy" && inv.Cmp(price) >= 0 || side == "sell" && inv.Cmp(price) <= 0 {
			return output{}, plugin.Invalid("not_on_adverse_side", "invalidation_price")
		}
	} else {
		if strings.TrimSpace(in.Invalidation) != "" || strings.TrimSpace(in.StopOrder) != "" {
			return output{}, plugin.Invalid("computed_for_exit_buy", "invalidation_price")
		}
		pct, err := positive("exit_buy_distance_pct", in.DistancePct, defaultDistance)
		if err != nil || pct.Cmp(big.NewRat(100, 1)) >= 0 {
			return output{}, plugin.Invalid("percent_below_100", "exit_buy_distance_pct")
		}
		// A risk estimate only, not an order: round away from the price.
		below := new(big.Rat).Sub(big.NewRat(1, 1), new(big.Rat).Quo(pct, big.NewRat(100, 1)))
		inv = floor(new(big.Rat).Mul(price, below), tick)
		if inv.Sign() <= 0 {
			return output{}, plugin.Invalid("invalidation_below_tick", "exit_buy_distance_pct")
		}
	}
	// The server estimates the loss at the worse of the trigger and the
	// stop's limit price.
	lossPrice := inv
	if strings.TrimSpace(in.StopOrder) != "" {
		stop, err := positive("stop_order_price", in.StopOrder, "")
		if err != nil {
			return output{}, err
		}
		if side == "buy" && stop.Cmp(lossPrice) < 0 || side == "sell" && stop.Cmp(lossPrice) > 0 {
			lossPrice = stop
		}
	}

	// loss = value x (|price - loss price| / price + cost_bps / 10000)
	fraction := new(big.Rat).Sub(price, lossPrice)
	fraction.Abs(fraction).Quo(fraction, price)
	fraction.Add(fraction, big.NewRat(int64(cost), 10000))
	perUnit := new(big.Rat).Mul(new(big.Rat).Mul(price, unit), fraction)
	loss := func(q *big.Rat) *big.Rat { return new(big.Rat).Mul(q, perUnit) }
	budgetFor := func(q *big.Rat) *big.Rat { return new(big.Rat).Add(ceil(loss(q), cent), cent) }

	out := output{Status: "OK", Kind: kind, Side: side, Instrument: strings.TrimSpace(in.Instrument), CapUSDT: text(limit), Reasons: []string{}}
	if budgetFor(size).Cmp(limit) > 0 {
		if kind == "exit_buy" {
			out.Status = "NO_PLAN"
			out.Reasons = append(out.Reasons, "budget_above_cap")
		} else {
			// Cut the entry to fit the cap rather than split it.
			room := new(big.Rat).Sub(limit, new(big.Rat).Mul(big.NewRat(2, 1), cent))
			cut := new(big.Rat)
			if room.Sign() > 0 {
				cut = floor(new(big.Rat).Quo(room, perUnit), lot)
			}
			switch {
			case cut.Sign() <= 0:
				out.Status = "NO_PLAN"
				out.Reasons = append(out.Reasons, "one_lot_exceeds_cap")
			case minSize != nil && cut.Cmp(minSize) < 0:
				out.Status = "NO_PLAN"
				out.Reasons = append(out.Reasons, "reduced_size_below_minimum")
			default:
				out.Status = "SIZE_REDUCED"
				out.Reasons = append(out.Reasons, "size_reduced_to_cap")
			}
			size = cut
		}
	}
	if out.Status != "NO_PLAN" && minSize != nil && size.Cmp(minSize) < 0 {
		out.Status = "NO_PLAN"
		out.Reasons = append(out.Reasons, "size_below_minimum")
	}
	out.Size = text(size)
	out.ValueUSDT = text(ceil(new(big.Rat).Mul(new(big.Rat).Mul(size, price), unit), cent))
	out.EstimatedLoss = text(ceil(loss(size), cent))
	if out.Status != "NO_PLAN" {
		budget := budgetFor(size)
		if budget.Cmp(limit) > 0 {
			out.Status = "NO_PLAN"
			out.Reasons = append(out.Reasons, "budget_above_cap")
		} else {
			out.Plan = &plan{Reason: reason, MaxSize: text(size), Invalidation: text(inv), CostBps: cost, Budget: text(budget)}
		}
	}
	return out, nil
}

func main() { plugin.Main(id, analyze) }
