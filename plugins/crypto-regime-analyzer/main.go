// Command crypto-regime-analyzer computes a weighted regime score offline.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strconv"

	"github.com/atam84/okx-mcp/sdk/go"
)

const id = "crypto-regime-analyzer"

var weights = map[string]int64{
	"btc_trend": 25, "alt_breadth": 20, "dominance": 15,
	"funding": 15, "drawdown_vol": 15, "momentum_thrust": 10,
}

type input struct {
	Components map[string]map[string]any `json:"components"`
}
type output struct {
	Score     *float64           `json:"score"`
	Zone      string             `json:"zone"`
	Guidance  string             `json:"guidance"`
	Effective map[string]float64 `json:"effective_weights"`
	Available int                `json:"components_available"`
	Total     int                `json:"components_total"`
	Weight    float64            `json:"available_weight"`
}

// Round a nonnegative ratio once, preserving decimal ties.
func roundEven(value *big.Rat, scale int64) float64 {
	numerator := new(big.Int).Mul(value.Num(), big.NewInt(scale))
	n, rem := new(big.Int).QuoRem(numerator, value.Denom(), new(big.Int))
	cmp := rem.Lsh(rem, 1).Cmp(value.Denom())
	if cmp > 0 || cmp == 0 && n.Bit(0) == 1 {
		n.Add(n, big.NewInt(1))
	}
	return float64(n.Int64()) / float64(scale)
}

func analyze(in input) (output, error) {
	if in.Components == nil {
		return output{}, errors.New("missing components")
	}
	sum := new(big.Rat)
	var total int64
	result := output{Total: len(weights), Effective: map[string]float64{}}
	for key, component := range in.Components {
		weight, known := weights[key]
		available, ok := component["data_available"].(bool)
		if !known || !ok {
			return output{}, errors.New("invalid component")
		}
		if !available {
			continue
		}
		number, ok := component["score"].(json.Number)
		if !ok {
			return output{}, errors.New("numeric score required")
		}
		v, err := number.Float64()
		if err != nil || v < 0 || v > 100 {
			return output{}, errors.New("score out of range")
		}
		// Match the decimal representation of a decoded JSON number in the bridge.
		value, ok := new(big.Rat).SetString(strconv.FormatFloat(v, 'g', -1, 64))
		if !ok {
			return output{}, errors.New("invalid score")
		}
		sum.Add(sum, value.Mul(value, big.NewRat(weight, 1)))
		total += weight
		result.Available++
	}
	result.Weight = float64(total) / 100
	if result.Available < 4 || total < 65 {
		result.Zone = "UNKNOWN"
		result.Guidance = fmt.Sprintf("Insufficient component coverage for a regime classification (%d/%d components, %d%% model weight)", result.Available, result.Total, total)
		return result, nil
	}
	for key, component := range in.Components {
		if component["data_available"] == true {
			result.Effective[key] = roundEven(big.NewRat(weights[key], total), 10000)
		}
	}
	score := roundEven(sum.Quo(sum, big.NewRat(total, 1)), 10)
	result.Score = &score
	switch {
	case score >= 80:
		result.Zone, result.Guidance = "RISK_ON", "Broad risk-on conditions observed; review risk limits before decisions"
	case score >= 40:
		result.Zone, result.Guidance = "NEUTRAL", "Mixed conditions observed; no strong regime conclusion"
	default:
		result.Zone, result.Guidance = "RISK_OFF", "Defensive market conditions observed; review existing risk controls"
	}
	return result, nil
}

func main() { plugin.Main(id, analyze) }
