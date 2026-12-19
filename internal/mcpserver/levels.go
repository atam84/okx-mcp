package mcpserver

import (
	"cmp"
	"context"
	"math/big"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type PriceZone struct {
	Low         string    `json:"low"`
	High        string    `json:"high"`
	Tests       int       `json:"tests"`
	First       time.Time `json:"first_test_at"`
	Last        time.Time `json:"last_test_at"`
	Confirmed   time.Time `json:"confirmed_at" jsonschema:"close of the second candle following the last pivot"`
	DistancePct string    `json:"distance_pct" jsonschema:"absolute distance from the last close to the nearest edge in percent, zero inside the zone"`
}

type SpotLevels struct {
	Window      AnalysisWindow `json:"window"`
	Supports    []PriceZone    `json:"supports"`
	Resistances []PriceZone    `json:"resistances"`
}

func (s *service) getSpotLevels(ctx context.Context, _ *mcp.CallToolRequest, in analysisInput) (*mcp.CallToolResult, SpotLevels, error) {
	window, bars, err := s.analysisCandles(ctx, in)
	if err != nil {
		return nil, SpotLevels{}, err
	}
	return nil, SpotLevels{Window: window, Supports: priceZones(bars, true), Resistances: priceZones(bars, false)}, nil
}

// A pivot requires two closed candles on each side. On a flat extremum
// only the last candle qualifies, so a plateau counts as one test.
func priceZones(bars []ClosedCandle, support bool) []PriceZone {
	type pivot struct {
		index int
		price *big.Rat
	}
	prices := make([]*big.Rat, len(bars))
	direction := 1
	if !support {
		direction = -1
	}
	for i, b := range bars {
		raw := b.Low
		if !support {
			raw = b.High
		}
		prices[i] = marketDecimal(raw)
	}
	var pivots []pivot
	for i := 2; i < len(prices)-2; i++ {
		p := prices[i]
		if direction*p.Cmp(prices[i-1]) <= 0 && direction*p.Cmp(prices[i-2]) <= 0 &&
			direction*p.Cmp(prices[i+1]) < 0 && direction*p.Cmp(prices[i+2]) < 0 {
			pivots = append(pivots, pivot{i, p})
		}
	}
	slices.SortFunc(pivots, func(a, b pivot) int { return cmp.Or(a.price.Cmp(b.price), a.index-b.index) })
	closePrice := marketDecimal(bars[len(bars)-1].Close)
	zones := []PriceZone{}
	for i := 0; i < len(pivots); {
		start := pivots[i]
		first, last := start.index, start.index
		// Anchor each cluster to its minimum, never to the preceding pivot.
		// This prevents chaining many small differences into an unbounded zone.
		bound := new(big.Rat).Mul(start.price, big.NewRat(10020, 10000))
		j := i + 1
		for j < len(pivots) && pivots[j].price.Cmp(bound) <= 0 {
			first = min(first, pivots[j].index)
			last = max(last, pivots[j].index)
			j++
		}
		count := j - i
		i = j
		low, high := start.price, pivots[j-1].price
		if count < 2 || (support && low.Cmp(closePrice) > 0) || (!support && high.Cmp(closePrice) < 0) {
			continue
		}
		distance := new(big.Rat)
		if high.Cmp(closePrice) < 0 {
			distance.Abs(pctChangeRat(high, closePrice))
		}
		if low.Cmp(closePrice) > 0 {
			distance.Set(pctChangeRat(low, closePrice))
		}
		zones = append(zones, PriceZone{
			Low: preciseDecimal(low), High: preciseDecimal(high), Tests: count,
			First: bars[first].CloseTime, Last: bars[last].CloseTime, Confirmed: bars[last+2].CloseTime,
			DistancePct: preciseDecimal(distance),
		})
	}
	// Zones are disjoint and ordered by ascending price.
	if support {
		slices.Reverse(zones)
	}
	return zones[:min(10, len(zones))]
}
