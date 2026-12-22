package main

import (
	"math"

	"github.com/atam84/okx-mcp/sdk/go"
)

// The measures and the grid reproduce okx-trading's grid_scan.py operation
// for operation, so that both give the same numbers on the same candles.

type day struct {
	open, high, low, close, volume float64
}

// daily groups hourly candles by UTC day, the first and last days partial.
func daily(cs []plugin.Bar) []day {
	var out []day
	last := int64(-1)
	for _, c := range cs {
		d := c.OpenMS / 86_400_000
		if d != last {
			out = append(out, day{c.Open, c.High, c.Low, c.Close, c.VolumeUSDT})
			last = d
			continue
		}
		x := &out[len(out)-1]
		x.high = math.Max(x.high, c.High)
		x.low = math.Min(x.low, c.Low)
		x.close = c.Close
		x.volume += c.VolumeUSDT
	}
	return out
}

type measures struct {
	Days               int      `json:"days"`
	Last               float64  `json:"last"`
	ChangePct          float64  `json:"change_pct"`
	AvgDailyRangePct   float64  `json:"avg_daily_range_pct"`
	DailyVol30dPct     float64  `json:"daily_vol_30d_pct"`
	EfficiencyRatio    float64  `json:"efficiency_ratio"`
	AvgDailyVolumeUSDT float64  `json:"avg_daily_volume_usdt"`
	VsSMA7Pct          *float64 `json:"vs_sma7_pct"`
	VsSMA50Pct         *float64 `json:"vs_sma50_pct"`
}

func measure(cs []plugin.Bar) measures {
	ds := daily(cs)
	var rets []float64
	for i := 1; i < len(ds); i++ {
		rets = append(rets, ds[i].close/ds[i-1].close-1)
	}
	mean := 0.0
	for _, r := range rets {
		mean += r
	}
	mean /= float64(len(rets))
	tail := rets[max(0, len(rets)-30):]
	dev := 0.0
	for _, r := range tail {
		dev += (r - mean) * (r - mean)
	}
	path := 0.0
	for i := 1; i < len(cs); i++ {
		path += math.Abs(cs[i].Close - cs[i-1].Close)
	}
	er := 1.0
	if path != 0 {
		er = math.Abs(cs[len(cs)-1].Close-cs[0].Close) / path
	}
	rng, vol := 0.0, 0.0
	for _, d := range ds {
		rng += (d.high - d.low) / d.close
		vol += d.volume
	}
	last := cs[len(cs)-1].Close
	return measures{
		Days: len(ds), Last: last, ChangePct: (last/cs[0].Open - 1) * 100,
		AvgDailyRangePct: rng / float64(len(ds)) * 100, DailyVol30dPct: math.Sqrt(dev/float64(len(tail))) * 100,
		EfficiencyRatio: er, AvgDailyVolumeUSDT: vol / float64(len(ds)),
	}
}

// Grid is grid_scan.py's grid_backtest: a geometric grid of ±span around the
// first open, capital split evenly across the slots, the slots above the
// start bought at once, instant re-arming, and the intra-candle path
// low→high→close for green candles and high→low→close for red ones.
type Grid struct {
	Step          float64    `json:"step"`
	Levels        int        `json:"levels"`
	Range         [2]float64 `json:"range"`
	Buys          int        `json:"buys"`
	Sells         int        `json:"sells"`
	RealizedUSDT  float64    `json:"realized_usdt"`
	FinalValue    float64    `json:"final_value"`
	HoldValue     float64    `json:"hold_value"`
	EdgeVsHold    float64    `json:"edge_vs_hold"`
	TimeInsidePct float64    `json:"time_inside_pct"`
}

func levels(p0, step, span float64) []float64 {
	n := max(2, int(math.Ceil(math.Log(1+span)/math.Log(1+step))))
	var out []float64
	for i := -n; i <= n; i++ {
		out = append(out, p0*math.Pow(1+step, float64(i)))
	}
	return out
}

// path is the order in which a candle visits its prices.
func path(c plugin.Bar) [3]float64 {
	if c.Close >= c.Open {
		return [3]float64{c.Low, c.High, c.Close}
	}
	return [3]float64{c.High, c.Low, c.Close}
}

func grid(cs []plugin.Bar, step, span, capital, fee float64) Grid {
	p0 := cs[0].Open
	lv := levels(p0, step, span)
	slots := len(lv) - 1
	budget := capital / float64(slots)
	units := make([]float64, slots)
	usdt, coin := 0.0, 0.0
	for j := range slots {
		if lv[j] >= p0*(1-1e-12) {
			q := budget / lv[j]
			units[j] = q
			coin += q
			usdt += budget - q*p0*(1+fee)
		} else {
			usdt += budget
		}
	}
	startCoin, startUSDT := coin, usdt
	g := Grid{Step: step, Levels: len(lv), Range: [2]float64{lv[0], lv[len(lv)-1]}}
	inside := 0
	for _, c := range cs {
		for _, p := range path(c) {
			for j := range slots {
				q := units[j]
				if q == 0 && lv[j] >= p {
					q = budget / lv[j]
					usdt -= q * lv[j] * (1 + fee)
					coin += q
					units[j] = q
					g.Buys++
				} else if q > 0 && lv[j+1] <= p {
					usdt += q * lv[j+1] * (1 - fee)
					coin -= q
					units[j] = 0
					g.Sells++
					g.RealizedUSDT += q*(lv[j+1]-lv[j]) - q*(lv[j+1]+lv[j])*fee
				}
			}
		}
		if lv[0] <= c.Close && c.Close <= lv[len(lv)-1] {
			inside++
		}
	}
	last := cs[len(cs)-1].Close
	g.FinalValue = usdt + coin*last
	g.HoldValue = startUSDT + startCoin*last
	g.EdgeVsHold = g.FinalValue - g.HoldValue
	g.TimeInsidePct = float64(inside) / float64(len(cs)) * 100
	return g
}

// Ladder is strategy T on coins worth capital at the first open, split into
// equal tiers. Each unsold tier rests a sell at ref×(1+step)^k, k = 1, 2…,
// lowest first. A sold tier sets ref to its price and rests a buy-back of
// the same quantity one step lower, sell×(1−step); the gain stays in USDT.
// A buy-back sets ref to its price. While no tier is sold, a price one step
// or more under ref becomes the new ref. Orders fill at their limit price.
type Ladder struct {
	Step          float64 `json:"step"`
	Tiers         int     `json:"tiers"`
	Sells         int     `json:"sells"`
	Buybacks      int     `json:"buybacks"`
	RealizedUSDT  float64 `json:"realized_usdt"`
	FinalValue    float64 `json:"final_value"`
	HoldValue     float64 `json:"hold_value"`
	EdgeVsHold    float64 `json:"edge_vs_hold"`
	TimeInsidePct float64 `json:"time_inside_pct"`
	SoldAtEnd     int     `json:"sold_at_end"`
}

func ladder(cs []plugin.Bar, step float64, tiers int, capital, fee float64) Ladder {
	p0 := cs[0].Open
	start := capital / p0
	q := start / float64(tiers)
	usdt, coin, ref := 0.0, start, p0
	var backs []float64 // pending buy-backs, highest first
	l := Ladder{Step: step, Tiers: tiers}
	inside := 0
	for _, c := range cs {
		for _, p := range path(c) {
			for len(backs) < tiers && ref*(1+step) <= p {
				s := ref * (1 + step)
				usdt += q * s * (1 - fee)
				coin -= q
				ref = s
				backs = append([]float64{s * (1 - step)}, backs...)
				l.Sells++
			}
			for len(backs) > 0 && backs[0] >= p {
				b := backs[0]
				backs = backs[1:]
				usdt -= q * b * (1 + fee)
				coin += q
				ref = b
				s := b / (1 - step)
				l.Buybacks++
				l.RealizedUSDT += q*(s-b) - q*(s+b)*fee
			}
			if len(backs) == 0 && p <= ref*(1-step) {
				ref = p
			}
		}
		// Out of range: every tier sold and the price above the last sale.
		if len(backs) < tiers || c.Close <= ref {
			inside++
		}
	}
	last := cs[len(cs)-1].Close
	l.FinalValue = usdt + coin*last
	l.HoldValue = start * last
	l.EdgeVsHold = l.FinalValue - l.HoldValue
	l.TimeInsidePct = float64(inside) / float64(len(cs)) * 100
	l.SoldAtEnd = len(backs)
	return l
}
