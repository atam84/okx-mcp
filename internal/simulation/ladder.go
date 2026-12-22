package simulation

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// Ladder starting positions and buy-back sizes (PL-12).
const (
	StartCoins   = "coins"
	StartUSDT    = "usdt"
	StartMixed   = "mixed"
	BuybackAll   = "all"
	BuybackSameQ = "same_quantity"
)

// LadderConfig is a tier ladder, as okx-trading's strategy T: a core share
// is never traded; the rest is split into equal tiers on a trailing grid of
// step StepPct. A tier holding coins sells StepPct above the reference and
// rests a buy-back StepPct under its sale. When nothing is sold and the price
// falls StepPct under the reference, the reference follows it down.
type LadderConfig struct {
	CapitalUSDT float64 `json:"capital_usdt"`
	CorePct     float64 `json:"core_pct"`
	Tiers       int     `json:"tiers"`
	StepPct     float64 `json:"step_pct,omitempty"`
	// StartFrom says what the traded part holds at the start: coins (sell
	// first), usdt (buy first: one buy per tier, StepPct apart under the
	// start price) or mixed (CoinPct of the tiers as coins).
	StartFrom string  `json:"start_from"`
	CoinPct   float64 `json:"coin_pct,omitempty"`
	// Buyback all spends the tier's whole USDT, so coins grow in a fall;
	// same_quantity buys the sold quantity back (plus its fee) and keeps
	// the gain in USDT, as tiers.py in a bear regime.
	Buyback string `json:"buyback"`
	// StopPct, when positive, buys a sold tier back at market once the
	// price is StopPct above its sale (rally stop).
	StopPct  float64 `json:"stop_pct,omitempty"`
	MakerBps float64 `json:"maker_bps"`
	TakerBps float64 `json:"taker_bps"`
}

// LadderBar is one candle, oldest first.
type LadderBar struct {
	OpenMS                 int64
	Open, High, Low, Close float64
}

// LadderResult is one run over a window.
type LadderResult struct {
	From           string  `json:"from"`
	To             string  `json:"to"`
	Days           float64 `json:"days"`
	StartPrice     float64 `json:"start_price"`
	EndPrice       float64 `json:"end_price"`
	ValueUSDT      float64 `json:"value_usdt"`
	ResultUSDT     float64 `json:"result_usdt"`
	ResultPct      float64 `json:"result_pct"`
	HoldResultUSDT float64 `json:"hold_result_usdt"`
	VsHoldUSDT     float64 `json:"vs_hold_usdt"`
	RoundTrips     int     `json:"round_trips"`
	TripsPerDay    float64 `json:"round_trips_per_day"`
	Stops          int     `json:"stops"`
	AvgGainPerTrip float64 `json:"avg_gain_per_trip_usdt"`
	CoinsChangePct float64 `json:"coins_change_pct"`
	Coins          float64 `json:"coins"`
	USDT           float64 `json:"usdt"`
	KeptUSDT       float64 `json:"kept_usdt"`
	FeesUSDT       float64 `json:"fees_usdt"`
	WaitingBuys    int     `json:"waiting_buys"`
}

type ladderTier struct {
	usdt    float64 // USDT held, when waiting to buy
	sell    float64 // sale price; 0 for a buy-first tier
	back    float64 // buy price
	soldQty float64
}

// Normalize fills the defaults and checks the ranges.
func (c *LadderConfig) Normalize() error {
	if c.CapitalUSDT == 0 {
		c.CapitalUSDT = 100
	}
	if c.Tiers == 0 {
		c.Tiers = 4
	}
	if c.StartFrom == "" {
		c.StartFrom = StartCoins
	}
	if c.Buyback == "" {
		c.Buyback = BuybackAll
	}
	switch c.StartFrom {
	case StartCoins:
		c.CoinPct = 100
	case StartUSDT:
		c.CoinPct = 0
	case StartMixed:
		if c.CoinPct == 0 {
			c.CoinPct = 50
		}
	default:
		return errors.New("start_from must be coins, usdt or mixed")
	}
	switch {
	case c.Buyback != BuybackAll && c.Buyback != BuybackSameQ:
		return errors.New("buyback must be all or same_quantity")
	case !(c.CapitalUSDT >= 1 && c.CapitalUSDT <= 1e9):
		return errors.New("capital_usdt must be 1 to 1e9")
	case !(c.CorePct >= 0 && c.CorePct <= 95):
		return errors.New("core_pct must be 0 to 95")
	case c.Tiers < 1 || c.Tiers > 50:
		return errors.New("tiers must be 1 to 50")
	case !(c.StepPct >= 0.1 && c.StepPct <= 50):
		return errors.New("step_pct must be 0.1 to 50")
	case !(c.CoinPct >= 0 && c.CoinPct <= 100):
		return errors.New("coin_pct must be 0 to 100")
	case !(c.StopPct >= 0 && c.StopPct <= 100):
		return errors.New("stop_pct must be 0 (none) to 100")
	case !(c.MakerBps >= -10 && c.MakerBps <= 100 && c.TakerBps >= -10 && c.TakerBps <= 100):
		return errors.New("maker_bps and taker_bps must be -10 to 100")
	}
	return nil
}

// RunLadder runs the ladder over the candles, oldest first. Inside a candle the price
// goes open, low, high, close when it closes up, else open, high, low,
// close; an order fills at its own price when the path reaches it. Tiers sell
// only coins they hold, so the run never sells beyond the stock.
func RunLadder(cfg LadderConfig, bars []LadderBar, step time.Duration) (LadderResult, error) {
	var r LadderResult
	if err := cfg.Normalize(); err != nil {
		return r, err
	}
	if len(bars) < 2 {
		return r, errors.New("at least two candles are needed")
	}
	for _, b := range bars {
		if !(b.Open > 0 && b.High > 0 && b.Low > 0 && b.Close > 0) || b.Low > b.High {
			return r, fmt.Errorf("invalid candle at %s", time.UnixMilli(b.OpenMS).UTC().Format(time.RFC3339))
		}
	}
	m, t := cfg.MakerBps/1e4, cfg.TakerBps/1e4
	g, stop := cfg.StepPct/100, cfg.StopPct/100
	p0 := bars[0].Close
	// The same operations, in the same order, as tier_grid.py.
	coins0 := cfg.CapitalUSDT / p0
	coreShare := cfg.CorePct / 100
	core := coins0 * coreShare
	coinTiers := int(math.Round(float64(cfg.Tiers) * cfg.CoinPct / 100))
	var held []float64       // coin tiers, sold from the end
	var waiting []ladderTier // tiers holding USDT, in order
	for i := 0; i < coinTiers; i++ {
		held = append(held, coins0*(1-coreShare)/float64(cfg.Tiers))
	}
	for k := 1; k <= cfg.Tiers-coinTiers; k++ {
		waiting = append(waiting, ladderTier{usdt: cfg.CapitalUSDT * (1 - coreShare) / float64(cfg.Tiers), back: p0 * math.Pow(1-g, float64(k))})
	}
	ref := p0
	var gains []float64
	var kept float64
	buy := func(w ladderTier, px, fee float64) float64 {
		q := w.usdt / px * (1 - fee)
		if cfg.Buyback == BuybackSameQ && w.soldQty > 0 {
			if want := w.soldQty / (1 - fee); want*px <= w.usdt {
				q = w.soldQty
				spent := want * px
				kept += w.usdt - spent
				r.FeesUSDT += spent * fee
				gains = append(gains, w.usdt-spent)
				return q
			}
		}
		r.FeesUSDT += w.usdt * fee
		if w.soldQty > 0 {
			gains = append(gains, (q-w.soldQty)*px)
		}
		return q
	}
	// The first candle's path counts too: the run starts at its close
	// price, as tier_grid.py does.
	for _, b := range bars {
		path := [4]float64{b.Open, b.High, b.Low, b.Close}
		if b.Close >= b.Open {
			path = [4]float64{b.Open, b.Low, b.High, b.Close}
		}
		for _, p := range path {
			// Buy-backs and rally stops, in the order the tiers were sold.
			rest := waiting[:0:0]
			for _, w := range waiting {
				switch {
				case p <= w.back:
					held = append(held, buy(w, w.back, m))
					if w.soldQty > 0 {
						r.RoundTrips++
					}
					ref = w.back
				case stop > 0 && w.sell > 0 && p >= w.sell*(1+stop):
					held = append(held, buy(w, p, t))
					r.Stops++
					ref = p
				default:
					rest = append(rest, w)
				}
			}
			waiting = rest
			// Sales: one tier per step above the reference.
			for len(held) > 0 && p >= ref*(1+g) {
				px := ref * (1 + g)
				q := held[len(held)-1]
				held = held[:len(held)-1]
				r.FeesUSDT += q * px * m
				waiting = append(waiting, ladderTier{usdt: q * px * (1 - m), sell: px, back: px * (1 - g), soldQty: q})
				ref = px
			}
			if len(waiting) == 0 && p <= ref*(1-g) {
				ref = p
			}
		}
	}
	last := bars[len(bars)-1].Close
	coins := core
	for _, q := range held {
		coins += q
	}
	var usdt float64
	for _, w := range waiting {
		usdt += w.usdt
	}
	usdt += kept
	r.From = time.UnixMilli(bars[0].OpenMS).UTC().Format(time.RFC3339)
	r.To = time.UnixMilli(bars[len(bars)-1].OpenMS).Add(step).UTC().Format(time.RFC3339)
	r.Days = float64(len(bars)) * step.Hours() / 24
	r.StartPrice, r.EndPrice = p0, last
	r.Coins, r.USDT, r.KeptUSDT = coins, usdt, kept
	r.ValueUSDT = coins*last + usdt
	r.ResultUSDT = r.ValueUSDT - cfg.CapitalUSDT
	r.ResultPct = r.ResultUSDT / cfg.CapitalUSDT * 100
	r.HoldResultUSDT = coins0*last - cfg.CapitalUSDT
	r.VsHoldUSDT = r.ResultUSDT - r.HoldResultUSDT
	if r.Days > 0 {
		r.TripsPerDay = float64(r.RoundTrips) / r.Days
	}
	if len(gains) > 0 {
		var sum float64
		for _, x := range gains {
			sum += x
		}
		r.AvgGainPerTrip = sum / float64(len(gains))
	}
	r.CoinsChangePct = (coins/coins0 - 1) * 100
	r.WaitingBuys = len(waiting)
	return r, nil
}
