// Command signal-postmortem summarizes already classified five-day returns.
package main

import (
	"encoding/json"
	"errors"
	"math/big"
	"strconv"
	"strings"

	"github.com/atam84/okx-mcp/sdk/go"
)

const id = "signal-postmortem"

type input struct {
	Rows []map[string]any `json:"postmortems"`
}
type metrics struct {
	Total     int     `json:"sample_size"`
	True      int     `json:"true_positive"`
	False     int     `json:"false_positive"`
	Severe    int     `json:"false_positive_severe"`
	Mismatch  int     `json:"regime_mismatch"`
	Neutral   int     `json:"neutral"`
	Accuracy  float64 `json:"accuracy"`
	FalseRate float64 `json:"false_positive_rate"`
	Price     float64 `json:"avg_return_5d"`
	Signal    float64 `json:"avg_signal_return_5d"`
}
type output struct {
	Metrics map[string]metrics `json:"metrics"`
}
type accumulator struct {
	metrics
	price, signal big.Rat
}

func (a *accumulator) add(row map[string]any) error {
	direction, _ := row["predicted_direction"].(string)
	direction = strings.ToUpper(direction)
	returns, _ := row["realized_returns"].(map[string]any)
	raw, ok := returns["5d"].(json.Number)
	if !ok || direction != "LONG" && direction != "SHORT" {
		return errors.New("invalid return or direction")
	}
	v, err := raw.Float64()
	if err != nil {
		return err
	}
	price, ok := new(big.Rat).SetString(strconv.FormatFloat(v, 'g', -1, 64))
	if !ok {
		return errors.New("invalid decimal return")
	}
	switch row["outcome_category"] {
	case "TRUE_POSITIVE":
		a.True++
	case "FALSE_POSITIVE_SEVERE":
		a.Severe++
		fallthrough
	case "FALSE_POSITIVE":
		a.False++
	case "REGIME_MISMATCH":
		a.Mismatch++
	case "NEUTRAL":
		a.Neutral++
	default:
		return errors.New("unknown category")
	}
	a.Total++
	a.price.Add(&a.price, price)
	if direction == "SHORT" {
		a.signal.Sub(&a.signal, price)
	} else {
		a.signal.Add(&a.signal, price)
	}
	return nil
}

func (a *accumulator) summarize() metrics {
	m := a.metrics
	if decisions := m.True + m.False; decisions > 0 {
		m.Accuracy = float64(m.True) / float64(decisions)
	}
	m.FalseRate = float64(m.False) / float64(m.Total)
	n := big.NewRat(int64(m.Total), 1)
	m.Price, _ = new(big.Rat).Quo(&a.price, n).Float64()
	m.Signal, _ = new(big.Rat).Quo(&a.signal, n).Float64()
	return m
}
func analyze(in input) (output, error) {
	if in.Rows == nil {
		return output{}, errors.New("missing observations")
	}
	groups := map[string]*accumulator{}
	for _, row := range in.Rows {
		key, _ := row["source_skill"].(string)
		if strings.TrimSpace(key) == "" {
			return output{}, errors.New("missing source")
		}
		if groups[key] == nil {
			groups[key] = new(accumulator)
		}
		if err := groups[key].add(row); err != nil {
			return output{}, err
		}
	}
	out := output{Metrics: make(map[string]metrics, len(groups))}
	for key, group := range groups {
		out.Metrics[key] = group.summarize()
	}
	return out, nil
}
func main() { plugin.Main(id, analyze) }
