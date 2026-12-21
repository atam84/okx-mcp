package mcpserver

import (
	"context"
	"fmt"
	"math/big"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The prices describe hypothetical complete fills. Spread and slippage are
// already reflected in those prices. Only the separate binary model uses
// other_costs_bps.
type ProfitabilityInput struct {
	BuyPrice          string `json:"buy_price" jsonschema:"effective buy or repurchase price in USDT per unit, including execution slippage"`
	SellPrice         string `json:"sell_price" jsonschema:"effective sale price in USDT per unit, including execution slippage"`
	SizeUSDT          string `json:"size_usdt,omitempty" jsonschema:"positive starting notional in USDT, default 500"`
	BuyFeeBps         string `json:"buy_fee_bps,omitempty" jsonschema:"buy commission in basis points on base units received, default 10"`
	SellFeeBps        string `json:"sell_fee_bps,omitempty" jsonschema:"sell commission in basis points on USDT received, default 10"`
	WinProbabilityPct string `json:"win_probability_pct,omitempty" jsonschema:"hypothetical probability of success from 0 to 100 percent, default 60"`
	GainBps           string `json:"gain_bps,omitempty" jsonschema:"binary model gross gain on success in basis points, default 60"`
	LossBps           string `json:"loss_bps,omitempty" jsonschema:"binary model gross loss on failure in positive basis points, default 40"`
	OtherCostsBps     string `json:"other_costs_bps,omitempty" jsonschema:"additional round-trip spread and slippage in basis points for the binary model only, default 4"`
}

type cashCycle struct {
	InitialUSDT        string `json:"initial_usdt"`
	BuyFeeBase         string `json:"buy_fee_base"`
	AcquiredBase       string `json:"acquired_base" jsonschema:"base asset received after the buy fee, all sold on the second leg"`
	SellFeeUSDT        string `json:"sell_fee_usdt"`
	FinalUSDT          string `json:"final_usdt"`
	NetUSDT            string `json:"net_usdt"`
	BreakEvenSellPrice string `json:"break_even_sell_price"`
}

type inventoryCycle struct {
	SoldBase          string `json:"sold_base" jsonschema:"existing units sold, size_usdt divided by sell_price"`
	SellFeeUSDT       string `json:"sell_fee_usdt"`
	ProceedsUSDT      string `json:"proceeds_usdt" jsonschema:"net proceeds used in full to repurchase units"`
	BuyFeeBase        string `json:"buy_fee_base"`
	RepurchasedBase   string `json:"repurchased_base"`
	NetBase           string `json:"net_base" jsonschema:"net change in base units, not a USDT profit"`
	BreakEvenBuyPrice string `json:"break_even_buy_price"`
}

type binaryExpectation struct {
	Illustrative            bool   `json:"illustrative" jsonschema:"true when win_probability_pct, gain_bps or loss_bps uses a default: an example, not an estimate for this market"`
	WinProbabilityPct       string `json:"win_probability_pct"`
	GainBps                 string `json:"gain_bps"`
	LossBps                 string `json:"loss_bps"`
	OtherCostsBps           string `json:"other_costs_bps"`
	TotalCostBps            string `json:"total_cost_bps" jsonschema:"additive approximation for the independent binary scenario"`
	BreakEvenProbabilityPct string `json:"break_even_probability_pct"`
	BreakEvenPossible       bool   `json:"break_even_possible" jsonschema:"false if even 100 percent success cannot cover costs"`
	ExpectedNetBps          string `json:"expected_net_bps"`
	ExpectedNetUSDT         string `json:"expected_net_usdt"`
}

type ProfitabilityResult struct {
	BuyPrice     string            `json:"buy_price"`
	SellPrice    string            `json:"sell_price"`
	BuyFeeBps    string            `json:"buy_fee_bps"`
	SellFeeBps   string            `json:"sell_fee_bps"`
	DefaultsUsed []string          `json:"defaults_used" jsonschema:"fields using illustrative defaults"`
	BuyThenSell  cashCycle         `json:"buy_then_sell"`
	SellThenBuy  inventoryCycle    `json:"sell_then_buy"`
	BinaryModel  binaryExpectation `json:"binary_model" jsonschema:"independent hypothetical two-outcome model; no prediction from market data"`
}

// No service or exchange dependency: the calculator is deterministic even
// when the MCP server has access to an account.
func calculateSpotProfitability(_ context.Context, _ *mcp.CallToolRequest, in ProfitabilityInput) (*mcp.CallToolResult, ProfitabilityResult, error) {
	out, err := SpotProfitability(in)
	return nil, out, err
}

// SpotProfitability evaluates hypothetical fills and an independent binary scenario.
func SpotProfitability(in ProfitabilityInput) (ProfitabilityResult, error) {
	var zero ProfitabilityResult
	var size, buy, sell, buyFee, sellFee, probability, gain, loss, other *big.Rat
	defaults := []string{}
	for _, p := range []struct {
		name, raw, fallback string
		allowZero           bool
		dest                **big.Rat
	}{
		{"buy_price", in.BuyPrice, "", false, &buy},
		{"sell_price", in.SellPrice, "", false, &sell},
		{"size_usdt", in.SizeUSDT, "500", false, &size},
		{"buy_fee_bps", in.BuyFeeBps, "10", true, &buyFee},
		{"sell_fee_bps", in.SellFeeBps, "10", true, &sellFee},
		{"win_probability_pct", in.WinProbabilityPct, "60", true, &probability},
		{"gain_bps", in.GainBps, "60", false, &gain},
		{"loss_bps", in.LossBps, "40", false, &loss},
		{"other_costs_bps", in.OtherCostsBps, "4", true, &other},
	} {
		if p.raw == "" && p.fallback != "" {
			p.raw = p.fallback
			defaults = append(defaults, p.name)
		}
		value := marketDecimal(strings.TrimSpace(p.raw))
		if value == nil {
			return zero, fmt.Errorf("%s must be a non-negative plain decimal (up to 20 digits on each side of the decimal point)", p.name)
		}
		if !p.allowZero && value.Sign() == 0 {
			return zero, fmt.Errorf("%s must be greater than zero", p.name)
		}
		*p.dest = value
	}
	bps := big.NewRat(10000, 1)
	hundred := big.NewRat(100, 1)
	if buyFee.Cmp(bps) >= 0 || sellFee.Cmp(bps) >= 0 {
		return zero, fmt.Errorf("buy_fee_bps and sell_fee_bps must be less than 10000")
	}
	if probability.Cmp(hundred) > 0 {
		return zero, fmt.Errorf("win_probability_pct must be between 0 and 100")
	}

	// Each commission is deducted from the asset received on that leg.
	buyRate := new(big.Rat).Quo(buyFee, bps)
	sellRate := new(big.Rat).Quo(sellFee, bps)
	one := big.NewRat(1, 1)
	factor := mul(new(big.Rat).Sub(one, buyRate), new(big.Rat).Sub(one, sellRate))
	grossUnits := new(big.Rat).Quo(size, buy)
	buyCost := mul(grossUnits, buyRate)
	acquired := new(big.Rat).Sub(grossUnits, buyCost)
	grossCash := mul(acquired, sell)
	sellCost := mul(grossCash, sellRate)
	finalCash := new(big.Rat).Sub(grossCash, sellCost)

	sold := new(big.Rat).Quo(size, sell)
	saleFee := mul(size, sellRate)
	proceeds := new(big.Rat).Sub(size, saleFee)
	replacement := new(big.Rat).Quo(proceeds, buy)
	repurchaseFee := mul(replacement, buyRate)
	repurchased := new(big.Rat).Sub(replacement, repurchaseFee)

	model := spotExpectation(size, probability, gain, loss, new(big.Rat).Add(buyFee, sellFee), other)
	for _, name := range defaults {
		model.Illustrative = model.Illustrative || name == "win_probability_pct" || name == "gain_bps" || name == "loss_bps"
	}
	return ProfitabilityResult{
		BuyPrice:     preciseDecimal(buy),
		SellPrice:    preciseDecimal(sell),
		BuyFeeBps:    preciseDecimal(buyFee),
		SellFeeBps:   preciseDecimal(sellFee),
		DefaultsUsed: defaults,
		BuyThenSell: cashCycle{
			InitialUSDT:        preciseDecimal(size),
			BuyFeeBase:         preciseDecimal(buyCost),
			AcquiredBase:       preciseDecimal(acquired),
			SellFeeUSDT:        preciseDecimal(sellCost),
			FinalUSDT:          preciseDecimal(finalCash),
			NetUSDT:            preciseDecimal(new(big.Rat).Sub(finalCash, size)),
			BreakEvenSellPrice: preciseDecimal(new(big.Rat).Quo(buy, factor)),
		},
		SellThenBuy: inventoryCycle{
			SoldBase:          preciseDecimal(sold),
			SellFeeUSDT:       preciseDecimal(saleFee),
			ProceedsUSDT:      preciseDecimal(proceeds),
			BuyFeeBase:        preciseDecimal(repurchaseFee),
			RepurchasedBase:   preciseDecimal(repurchased),
			NetBase:           preciseDecimal(new(big.Rat).Sub(repurchased, sold)),
			BreakEvenBuyPrice: preciseDecimal(mul(sell, factor)),
		},
		BinaryModel: model,
	}, nil
}

// The additive cost model only uses the scenario parameters. It never
// adjusts the effective execution prices in the two accounting examples.
func spotExpectation(size, probability, gain, loss, fees, other *big.Rat) binaryExpectation {
	hundred := big.NewRat(100, 1)
	cost := new(big.Rat).Add(fees, other)
	rangeBps := new(big.Rat).Add(gain, loss)
	required := new(big.Rat).Add(loss, cost)
	threshold := new(big.Rat).Quo(mul(required, hundred), rangeBps)
	expected := new(big.Rat).Quo(mul(probability, rangeBps), hundred)
	expected.Sub(expected, required)
	return binaryExpectation{
		WinProbabilityPct:       preciseDecimal(probability),
		GainBps:                 preciseDecimal(gain),
		LossBps:                 preciseDecimal(loss),
		OtherCostsBps:           preciseDecimal(other),
		TotalCostBps:            preciseDecimal(cost),
		BreakEvenProbabilityPct: preciseDecimal(threshold),
		BreakEvenPossible:       threshold.Cmp(hundred) <= 0,
		ExpectedNetBps:          preciseDecimal(expected),
		ExpectedNetUSDT:         preciseDecimal(new(big.Rat).Quo(mul(size, expected), big.NewRat(10000, 1))),
	}
}
