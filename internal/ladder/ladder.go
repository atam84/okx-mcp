// Package ladder backtests a tier ladder (PL-12) on stored Spot candles,
// completed from OKX's public candles. It never needs a key and never sends
// an order.
package ladder

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/marketdata"
	"okx-mcp/internal/simulation"
)

// Defaults and limits of a request. The defaults are okx-trading's tested
// ladder: half the capital kept as a core, four tiers, 180 days of 5-minute
// candles and OKX's base Spot fees.
const (
	DefaultDays     = 180
	DefaultCorePct  = 50
	DefaultMakerBps = 8
	DefaultTakerBps = 10
	MaxDays         = 365
	maxSteps        = 6
	maxMissingShare = 0.10
)

// DefaultSteps are okx-trading's tested steps, in percent.
var DefaultSteps = []float64{1.5, 2, 3}

// Request is one backtest: a window of candles and the ladder to run on it
// for each step. Config.StepPct is ignored: Steps gives them.
type Request struct {
	Instrument string
	Timeframe  string // 5m (default) or 1h
	Days       int
	AsOf       time.Time
	Offline    bool
	Steps      []float64
	Config     simulation.LadderConfig
}

// Run is one step: the whole window, then each half on its own, as the
// okx-trading tests compare a rising and a falling half.
type Run struct {
	StepPct    float64                 `json:"step_pct"`
	Full       simulation.LadderResult `json:"full"`
	FirstHalf  simulation.LadderResult `json:"first_half"`
	SecondHalf simulation.LadderResult `json:"second_half"`
}

// Report answers a request.
type Report struct {
	Instrument  string                  `json:"instrument"`
	Timeframe   string                  `json:"timeframe"`
	From        string                  `json:"from"`
	To          string                  `json:"to"`
	Candles     int                     `json:"candles"`
	Missing     int                     `json:"missing_candles"`
	Fetched     int                     `json:"fetched_candles"`
	FetchNote   string                  `json:"fetch_note,omitempty"`
	Config      simulation.LadderConfig `json:"config"`
	Runs        []Run                   `json:"runs"`
	Assumptions []string                `json:"assumptions"`
}

var assumptions = []string{
	"Spot only: a tier sells only coins it holds, so the run never sells beyond the stock and never borrows.",
	"Inside a candle the price goes open, low, high, close when it closes up, else open, high, low, close. A resting order fills at its own price when that path reaches it, with the maker fee; a rally stop fills at the touching price with the taker fee.",
	"Tick size, lot size, minimum order size, queue position and order book depth are ignored. Values are per capital_usdt at the last close of the window.",
	"hold_result_usdt holds the whole capital in the coin from the first close. With start_from usdt, staying in USDT (a result of 0) is the other comparison.",
	"Missing candles are skipped, so the price jumps over them. Each half starts again from capital_usdt.",
}

// Backtest reads the candles and runs the ladder for every step.
func Backtest(ctx context.Context, sup marketdata.Supplier, req Request) (Report, error) {
	r := Report{Instrument: strings.ToUpper(strings.TrimSpace(req.Instrument)), Timeframe: strings.ToLower(strings.TrimSpace(req.Timeframe)), Assumptions: assumptions}
	if r.Timeframe == "" {
		r.Timeframe = "5m"
	}
	if r.Timeframe != "5m" && r.Timeframe != "1h" {
		return r, errors.New("timeframe must be 5m or 1h")
	}
	if !bars.SpotUSDT.MatchString(r.Instrument) || r.Instrument == "USDT-USDT" {
		return r, errors.New("instrument must be a Spot USDT pair such as OP-USDT")
	}
	days := req.Days
	if days == 0 {
		days = DefaultDays
	}
	if days < 7 || days > MaxDays {
		return r, fmt.Errorf("days must be 7 to %d", MaxDays)
	}
	var steps []float64
	for _, s := range req.Steps {
		if !slices.Contains(steps, s) {
			steps = append(steps, s)
		}
	}
	if len(steps) == 0 {
		steps = DefaultSteps
	}
	if len(steps) > maxSteps {
		return r, fmt.Errorf("give at most %d steps", maxSteps)
	}
	cfg := req.Config
	for _, s := range steps {
		cfg.StepPct = s
		if err := cfg.Normalize(); err != nil {
			return r, err
		}
	}
	r.Config = cfg
	r.Config.StepPct = 0
	now := time.Now()
	if sup.Now != nil {
		now = sup.Now()
	}
	asOf := req.AsOf
	if asOf.IsZero() {
		asOf = now
	}
	if asOf.After(now) {
		return r, errors.New("as_of cannot be in the future")
	}
	step := bars.Steps[r.Timeframe]
	count := days * int(24*time.Hour/step)
	series, note, err := sup.Window(ctx, r.Instrument, r.Timeframe, count, asOf, req.Offline)
	if err != nil {
		return r, err
	}
	r.From, r.To = series.Start.UTC().Format(time.RFC3339), series.End.UTC().Format(time.RFC3339)
	r.Candles, r.Missing, r.Fetched, r.FetchNote = len(series.Bars), series.Missing, series.Fetched, note
	if len(series.Bars) < 2 || float64(series.Missing) > maxMissingShare*float64(count) {
		hint := "call again to fetch more, or run okx-mcp data backfill for this pair and timeframe"
		if req.Offline {
			hint = "run without offline, or okx-mcp data backfill first"
		}
		return r, fmt.Errorf("%d of %d candles are missing in the window (more than %.0f%%): %s", series.Missing, count, maxMissingShare*100, hint)
	}
	in := make([]simulation.LadderBar, len(series.Bars))
	for i, b := range series.Bars {
		in[i] = simulation.LadderBar{OpenMS: b.OpenMS, Open: b.Open, High: b.High, Low: b.Low, Close: b.Close}
	}
	mid := len(in) / 2
	for _, s := range steps {
		c := cfg
		c.StepPct = s
		run := Run{StepPct: s}
		for _, part := range []struct {
			out  *simulation.LadderResult
			bars []simulation.LadderBar
		}{{&run.Full, in}, {&run.FirstHalf, in[:mid]}, {&run.SecondHalf, in[mid:]}} {
			if *part.out, err = simulation.RunLadder(c, part.bars, step); err != nil {
				return r, err
			}
		}
		r.Runs = append(r.Runs, run)
	}
	return r, nil
}
