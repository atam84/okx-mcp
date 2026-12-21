package main

import (
	"errors"
	plugin "github.com/atam84/okx-mcp/sdk/go"
	"math"
)

type input struct {
	Quantity float64 `json:"quantity"`
	Price    float64 `json:"price"`
	Future   float64 `json:"future"`
	Cost     float64 `json:"cost_bps"`
}
type scenario struct {
	Sold       int     `json:"sold_percent"`
	Cash       float64 `json:"sale_proceeds"`
	Final      float64 `json:"marked_value"`
	Difference float64 `json:"vs_hold"`
}
type output struct {
	Scenarios  []scenario `json:"scenarios"`
	Assessment string     `json:"assessment"`
}

func analyze(i input) (output, error) {
	if i.Quantity <= 0 || i.Price <= 0 || i.Future <= 0 || i.Cost < 0 || i.Cost >= 10000 || math.IsInf(i.Quantity*(i.Price+i.Future), 0) {
		return output{}, errors.New("invalid scenario")
	}
	out := output{Assessment: "NO_AUTOMATIC_ACTION"}
	hold := i.Quantity * i.Future
	for _, percent := range []int{0, 25, 50, 100} {
		sold := i.Quantity * (float64(percent) / 100)
		cash := sold * i.Price * (1 - i.Cost/10000)
		final := (i.Quantity-sold)*i.Future + cash
		out.Scenarios = append(out.Scenarios, scenario{percent, cash, final, final - hold})
	}
	return out, nil
}
func main() { plugin.Main("news-market-strategy", analyze) }
