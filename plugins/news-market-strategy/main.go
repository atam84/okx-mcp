package main

import (
	"errors"
	plugin "github.com/atam84/okx-mcp/sdk/go"
	"math"
)

type alternative struct {
	Asset  string  `json:"asset"`
	Price  float64 `json:"price"`
	Future float64 `json:"future"`
}
type input struct {
	Alternative *alternative `json:"alternative,omitempty"`
	Quantity    float64      `json:"quantity"`
	Price       float64      `json:"price"`
	Future      float64      `json:"future"`
	Cost        float64      `json:"cost_bps"`
}
type scenario struct {
	ReentryQuantity float64  `json:"quantity_after_reentry"`
	RotatedValue    *float64 `json:"rotated_value,omitempty"`
	Sold            int      `json:"sold_percent"`
	Cash            float64  `json:"sale_proceeds"`
	Final           float64  `json:"marked_value"`
	Difference      float64  `json:"vs_hold"`
}
type output struct {
	BreakEven  float64    `json:"reentry_break_even"`
	Target     string     `json:"rotation_asset,omitempty"`
	Scenarios  []scenario `json:"scenarios"`
	Assessment string     `json:"assessment"`
}

func analyze(i input) (output, error) {
	if i.Quantity <= 0 || i.Price <= 0 || i.Future <= 0 || i.Cost < 0 || i.Cost >= 10000 || math.IsInf(i.Quantity*(i.Price+i.Future), 0) {
		return output{}, errors.New("invalid scenario")
	}
	out := output{Assessment: "NO_AUTOMATIC_ACTION"}
	buy := 1 + i.Cost/10000
	out.BreakEven = i.Price * (1 - i.Cost/10000) / buy
	if a := i.Alternative; a != nil {
		if a.Asset == "" || a.Price <= 0 || a.Future <= 0 {
			return output{}, errors.New("invalid alternative")
		}
		out.Target = a.Asset
	}
	hold := i.Quantity * i.Future
	for _, percent := range []int{0, 25, 50, 100} {
		sold := i.Quantity * (float64(percent) / 100)
		cash := sold * i.Price * (1 - i.Cost/10000)
		final := (i.Quantity-sold)*i.Future + cash
		row := scenario{Sold: percent, Cash: cash, Final: final, Difference: final - hold, ReentryQuantity: i.Quantity - sold + cash/buy/i.Future}
		if a := i.Alternative; a != nil {
			rotated := (i.Quantity-sold)*i.Future + cash/buy/a.Price*a.Future
			row.RotatedValue = &rotated
		}
		out.Scenarios = append(out.Scenarios, row)
	}
	return out, nil
}
func main() { plugin.Main("news-market-strategy", analyze) }
