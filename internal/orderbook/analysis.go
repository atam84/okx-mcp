package orderbook

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"

	"okx-mcp/internal/portfolio"
)

// Analysis is a pair of independent, gross simulations on the same verified
// snapshot. Neither consumes inventory or changes the book for the other.
type Analysis struct {
	Instrument string            `json:"instrument"`
	Demo       bool              `json:"demo"`
	ObservedAt time.Time         `json:"observed_at"`
	ReceivedAt time.Time         `json:"received_at"`
	Sequence   int64             `json:"sequence"`
	Resyncs    int               `json:"resyncs"`
	Size       string            `json:"size"`
	SizeUnit   string            `json:"size_unit" jsonschema:"usdt for quote budget or gross proceeds, base for asset quantity"`
	Midpoint   string            `json:"midpoint"`
	BandBps    string            `json:"band_bps"`
	Spread     SpreadStats       `json:"spread"`
	Buy        ExecutionEstimate `json:"buy" jsonschema:"consumes asks, before fees"`
	Sell       ExecutionEstimate `json:"sell" jsonschema:"consumes bids, before fees"`
}

type ExecutionEstimate struct {
	BestPrice      string `json:"best_price"`
	VisibleLevels  int    `json:"visible_levels"`
	VisibleUSDT    string `json:"visible_usdt"`
	DepthUSDT      string `json:"depth_usdt" jsonschema:"visible notional within band_bps of midpoint"`
	BandTruncated  bool   `json:"band_truncated" jsonschema:"channel depth limit reached while still inside the band"`
	Complete       bool   `json:"complete"`
	UnfilledSize   string `json:"unfilled_size" jsonschema:"unmatched amount in size_unit, never extrapolated"`
	FilledQuantity string `json:"filled_quantity" jsonschema:"executed quantity of the base asset"`
	FilledUSDT     string `json:"filled_usdt"`
	LevelsUsed     int    `json:"levels_used"`
	WorstPrice     string `json:"worst_price"`
	AveragePrice   string `json:"average_price" jsonschema:"volume weighted price of the filled portion only"`
	SlippageBps    string `json:"slippage_bps" jsonschema:"adverse deviation of average price from the best price on the consumed side"`
}

type SpreadStats struct {
	CurrentBps     string  `json:"current_bps"`
	MinBps         string  `json:"min_bps" jsonschema:"minimum since last snapshot"`
	MaxBps         string  `json:"max_bps" jsonschema:"maximum since last snapshot"`
	Observations   int     `json:"observations" jsonschema:"snapshot and updates since last resynchronization"`
	SampledSeconds int     `json:"sampled_seconds" jsonschema:"distinct completed UTC seconds sampled in trailing 30 minutes"`
	P95Bps         *string `json:"p95_30m_bps" jsonschema:"95th percentile, null unless all 1800 seconds are covered"`
}

const windowSeconds = 30 * 60

type spreadSample struct {
	second int64
	bps    *big.Rat
}

// Analyzer keeps the final book plus at most one sample per second.
// The sample for the still-open second is separate from the 30-minute ring.
type Analyzer struct {
	size, band *big.Rat
	midpoint   *big.Rat
	unit       string
	last       View
	low, high  *big.Rat
	count      int
	current    spreadSample
	samples    [windowSeconds]spreadSample
}

func positiveNumber(text string) (*big.Rat, error) {
	text = strings.TrimSpace(text)
	if numberPattern.MatchString(text) {
		n, ok := new(big.Rat).SetString(text)
		if ok && n.Sign() > 0 {
			return n, nil
		}
	}
	return nil, errors.New("expected a positive plain decimal")
}

func NewAnalyzer(sizeUSDT, quantity, bandBps string) (*Analyzer, error) {
	if (sizeUSDT == "") == (quantity == "") {
		return nil, errors.New("provide exactly one of size_usdt or quantity")
	}
	raw, unit := sizeUSDT, "usdt"
	if quantity != "" {
		raw, unit = quantity, "base"
	}
	size, err := positiveNumber(raw)
	if err != nil {
		return nil, fmt.Errorf("order size: %w", err)
	}
	if bandBps == "" {
		bandBps = "5"
	}
	band, err := positiveNumber(bandBps)
	if err != nil || band.Cmp(big.NewRat(10000, 1)) >= 0 {
		return nil, errors.New("band_bps must be greater than 0 and less than 10000")
	}
	return &Analyzer{size: size, unit: unit, band: band}, nil
}

func bps(diff, reference *big.Rat) *big.Rat {
	return new(big.Rat).Quo(new(big.Rat).Mul(diff, big.NewRat(10000, 1)), reference)
}

// Observe receives complete, ordered views from Stream.Watch or Stream.Replay.
func (a *Analyzer) Observe(v View) error {
	if len(v.Bids) == 0 || len(v.Asks) == 0 || v.ObservedAt.UnixMilli() <= 0 {
		return errors.New("missing timestamp or side in order book")
	}
	bid, err := positiveNumber(v.Bids[0].Price)
	if err != nil {
		return err
	}
	ask, err := positiveNumber(v.Asks[0].Price)
	if err != nil || bid.Cmp(ask) >= 0 {
		return errors.New("invalid best prices")
	}
	mid := new(big.Rat).Quo(new(big.Rat).Add(ask, bid), big.NewRat(2, 1))
	spread := bps(new(big.Rat).Sub(ask, bid), mid)
	second := v.ObservedAt.Unix()
	if v.Updates == 0 {
		// Never combine samples from opposite sides of a sequence gap.
		clear(a.samples[:])
		a.count = 0
		a.low, a.high = spread, spread
	} else {
		if a.count == 0 || v.Instrument != a.last.Instrument || v.Demo != a.last.Demo || v.ObservedAt.Before(a.last.ObservedAt) {
			return errors.New("discontinuous observations")
		}
		if second != a.current.second {
			a.samples[a.current.second%windowSeconds] = a.current
		}
		if spread.Cmp(a.low) < 0 {
			a.low = spread
		}
		if spread.Cmp(a.high) > 0 {
			a.high = spread
		}
	}
	a.current = spreadSample{second, spread}
	a.midpoint = mid
	a.count++
	a.last = v
	return nil
}

func (a *Analyzer) spreadStats() SpreadStats {
	out := SpreadStats{
		CurrentBps:   portfolio.FormatDecimal(a.current.bps, 12),
		MinBps:       portfolio.FormatDecimal(a.low, 12),
		MaxBps:       portfolio.FormatDecimal(a.high, 12),
		Observations: a.count,
	}
	values := make([]*big.Rat, 0, windowSeconds)
	for _, sample := range a.samples {
		if sample.bps != nil && sample.second >= a.current.second-windowSeconds {
			values = append(values, sample.bps)
		}
	}
	out.SampledSeconds = len(values)
	if len(values) == windowSeconds {
		slices.SortFunc(values, (*big.Rat).Cmp)
		// Nearest rank, with exactly 1800 equally weighted samples.
		p95 := portfolio.FormatDecimal(values[windowSeconds*95/100-1], 12)
		out.P95Bps = &p95
	}
	return out
}

func (a *Analyzer) Result() (Analysis, error) {
	if a.count == 0 {
		return Analysis{}, errors.New("no verified book to analyze")
	}
	v := a.last
	mid := a.midpoint
	radius := new(big.Rat).Quo(new(big.Rat).Mul(mid, a.band), big.NewRat(10000, 1))
	buy, err := a.walk(v.Asks, new(big.Rat).Add(mid, radius), true)
	if err != nil {
		return Analysis{}, err
	}
	sell, err := a.walk(v.Bids, new(big.Rat).Sub(mid, radius), false)
	if err != nil {
		return Analysis{}, err
	}
	return Analysis{
		Instrument: v.Instrument, Demo: v.Demo,
		ObservedAt: v.ObservedAt, ReceivedAt: v.ReceivedAt,
		Sequence: v.Sequence, Resyncs: v.Resyncs,
		Size: portfolio.FormatDecimal(a.size, 20), SizeUnit: a.unit,
		BandBps: portfolio.FormatDecimal(a.band, 20), Midpoint: portfolio.FormatDecimal(mid, 21),
		Spread: a.spreadStats(), Buy: buy, Sell: sell,
	}, nil
}

// walk fills up to the requested size using all visible levels. The band
// limits only the depth statistic, never the simulated fill.
func (a *Analyzer) walk(levels []Level, edge *big.Rat, buy bool) (ExecutionEstimate, error) {
	out := ExecutionEstimate{BestPrice: levels[0].Price, VisibleLevels: len(levels)}
	remaining := new(big.Rat).Set(a.size)
	base, quote, depth, visible := new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat)
	var best *big.Rat
	for i, l := range levels {
		p, err := positiveNumber(l.Price)
		if err != nil {
			return ExecutionEstimate{}, err
		}
		q, err := positiveNumber(l.Quantity)
		if err != nil {
			return ExecutionEstimate{}, err
		}
		if i == 0 {
			best = p
		}
		value := new(big.Rat).Mul(p, q)
		visible.Add(visible, value)
		if (buy && p.Cmp(edge) <= 0) || (!buy && p.Cmp(edge) >= 0) {
			depth.Add(depth, value)
			out.BandTruncated = i+1 == MaxDepth && p.Cmp(edge) != 0
		}
		if remaining.Sign() == 0 {
			continue
		}
		if a.unit == "usdt" {
			if value.Cmp(remaining) > 0 {
				value.Set(remaining)
				q.Quo(value, p)
			}
			remaining.Sub(remaining, value)
		} else {
			if q.Cmp(remaining) > 0 {
				q.Set(remaining)
				value.Mul(p, q)
			}
			remaining.Sub(remaining, q)
		}
		base.Add(base, q)
		quote.Add(quote, value)
		out.WorstPrice = l.Price
		out.LevelsUsed++
	}
	avg := new(big.Rat).Quo(quote, base)
	diff := new(big.Rat).Sub(avg, best)
	if !buy {
		diff.Neg(diff)
	}
	out.VisibleUSDT = portfolio.FormatDecimal(visible, 40)
	out.DepthUSDT = portfolio.FormatDecimal(depth, 40)
	out.Complete = remaining.Sign() == 0
	out.UnfilledSize = portfolio.FormatDecimal(remaining, 40)
	out.FilledQuantity = portfolio.FormatDecimal(base, 40)
	out.FilledUSDT = portfolio.FormatDecimal(quote, 40)
	out.AveragePrice = portfolio.FormatDecimal(avg, 20)
	out.SlippageBps = portfolio.FormatDecimal(bps(diff, best), 12)
	return out, nil
}
