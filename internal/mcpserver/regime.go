package mcpserver

import (
	"context"
	"fmt"
	"math/big"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	regimeHours = 100
	vwapBars    = 12
	btcPair     = "BTC-USDT"
)

type regimeInput struct {
	Instrument   string `json:"instrument" jsonschema:"Spot USDT pair such as ETH-USDT. BTC-USDT is also evaluated for other pairs"`
	AsOf         string `json:"as_of,omitempty" jsonschema:"RFC 3339 decision time, defaults to now. Report only observations known at this time"`
	Offline      bool   `json:"offline,omitempty" jsonschema:"use only locally cached closed candles"`
	Incident     bool   `json:"incident,omitempty" jsonschema:"known incident at decision time, immediately blocks new simulated entries"`
	MaxRangeBps  string `json:"max_range_bps,omitempty" jsonschema:"shock threshold for (high minus low) over open on a closed 5m bar, default 200 basis points"`
	SpreadBps    string `json:"spread_bps,omitempty" jsonschema:"optional observed spread at decision time in basis points"`
	MaxSpreadBps string `json:"max_spread_bps,omitempty" jsonschema:"maximum spread if observed, default 2 basis points"`
	LatencyMS    *int64 `json:"latency_ms,omitempty" jsonschema:"observed latency at decision time, requires max_latency_ms"`
	MaxLatencyMS *int64 `json:"max_latency_ms,omitempty" jsonschema:"latency threshold in milliseconds, requires latency_ms"`
}

type regimeResult struct {
	Instrument string         `json:"instrument"`
	AsOf       time.Time      `json:"as_of"`
	Offline    bool           `json:"offline"`
	Regime     string         `json:"regime" jsonschema:"uptrend, downtrend, neutral or shock after BTC and shock checks"`
	Abstain    bool           `json:"abstain" jsonschema:"true blocks new simulated entries. False only means this regime filter passed"`
	Reasons    []string       `json:"reasons"`
	Parameters regimeInput    `json:"parameters" jsonschema:"effective thresholds and caller observations at decision time"`
	Markets    []marketRegime `json:"markets" jsonschema:"requested pair then BTC if applicable. An immediate shock can stop evaluation early"`
}

type marketRegime struct {
	Instrument string        `json:"instrument"`
	Regime     string        `json:"regime"`
	Reason     string        `json:"reason,omitempty"`
	RangeBps   string        `json:"range_bps,omitempty" jsonschema:"latest closed 5m high-low range relative to open in basis points"`
	Checks     []regimeCheck `json:"checks" jsonschema:"older then newer 5m close when both windows are available"`
}

type regimeCheck struct {
	CloseTime       time.Time `json:"close_time"`
	ClosePrice      string    `json:"close_price"`
	HourlyCloseTime time.Time `json:"hourly_close_time"`
	EMA20           string    `json:"ema20_1h"`
	EMA50           string    `json:"ema50_1h"`
	Change          string    `json:"ema20_change_3h" jsonschema:"signed change in hourly EMA20 over three hours in USDT per unit"`
	VWAP            string    `json:"vwap_1h"`
	Regime          string    `json:"regime"`
}

// External observations are optional. Never substitute a current quote or
// network timing for an observation at a historical cutoff.
func (in *regimeInput) shockChecks() (*big.Rat, []string, error) {
	if in.MaxRangeBps == "" {
		in.MaxRangeBps = "200"
	}
	if in.MaxSpreadBps == "" {
		in.MaxSpreadBps = "2"
	}
	maxRange, maxSpread := marketDecimal(in.MaxRangeBps), marketDecimal(in.MaxSpreadBps)
	if maxRange == nil || maxSpread == nil {
		return nil, nil, fmt.Errorf("max_range_bps and max_spread_bps must be non-negative plain decimals")
	}
	reasons := []string{}
	if in.Incident {
		reasons = append(reasons, "incident")
	}
	if in.SpreadBps != "" {
		spread := marketDecimal(in.SpreadBps)
		if spread == nil {
			return nil, nil, fmt.Errorf("spread_bps must be a non-negative plain decimal")
		}
		if spread.Cmp(maxSpread) > 0 {
			reasons = append(reasons, "spread_exceeded")
		}
	}
	if in.LatencyMS != nil || in.MaxLatencyMS != nil {
		if in.LatencyMS == nil || in.MaxLatencyMS == nil || *in.LatencyMS < 0 || *in.MaxLatencyMS < 0 {
			return nil, nil, fmt.Errorf("latency_ms and max_latency_ms must be supplied together as non-negative integers")
		}
		if *in.LatencyMS > *in.MaxLatencyMS {
			reasons = append(reasons, "latency_exceeded")
		}
	}
	return maxRange, reasons, nil
}

func (s *service) analyzeSpotRegime(ctx context.Context, _ *mcp.CallToolRequest, in regimeInput) (*mcp.CallToolResult, regimeResult, error) {
	var zero regimeResult
	limit := vwapBars + 1
	req, err := candleRequest(candlesInput{
		Instrument: in.Instrument, AsOf: in.AsOf, Offline: in.Offline, Timeframes: []string{"5m"}, Limit: &limit,
	}, s.opts.Now())
	if err != nil {
		return nil, zero, err
	}
	maxRange, reasons, err := in.shockChecks()
	if err != nil {
		return nil, zero, err
	}
	in.Instrument, in.AsOf = req.Instrument, req.AsOf.Format(time.RFC3339Nano)
	out := regimeResult{Instrument: req.Instrument, AsOf: req.AsOf, Offline: req.Offline, Parameters: in,
		Regime: "neutral", Abstain: true, Reasons: reasons, Markets: []marketRegime{}}
	if len(reasons) > 0 {
		out.Regime = "shock"
		return nil, out, nil
	}
	pairs := []string{req.Instrument}
	if req.Instrument != btcPair {
		pairs = append(pairs, btcPair)
	}
	for _, pair := range pairs {
		req.Instrument = pair
		m, err := s.marketRegime(ctx, req, maxRange)
		if err != nil {
			return nil, zero, err
		}
		out.Markets = append(out.Markets, m)
		if m.Reason != "" {
			out.Reasons = append(out.Reasons, pair+" "+m.Reason)
		}
		if m.Regime == "shock" {
			out.Regime = "shock"
			return nil, out, nil
		}
	}
	if len(out.Reasons) == 0 {
		if len(out.Markets) == 2 && out.Markets[0].Regime != out.Markets[1].Regime {
			out.Reasons = append(out.Reasons, "btc_conflict")
		} else {
			out.Regime, out.Abstain = out.Markets[0].Regime, false
		}
	}
	return nil, out, nil
}

func (s *service) marketRegime(ctx context.Context, req CandleHistory, maxRange *big.Rat) (marketRegime, error) {
	m := marketRegime{Instrument: req.Instrument, Regime: "neutral", Checks: []regimeCheck{}}
	// Each market fills its own copy of the common five-minute window.
	req.Series = slices.Clone(req.Series)
	history, err := s.loadCandles(ctx, req)
	if err != nil {
		return m, err
	}
	short := history.Series[0]
	bars := short.Candles
	// The latest shock takes priority even if an older slot is missing.
	if n := len(bars); n > 0 && bars[n-1].CloseTime.Equal(short.End) {
		r := candleRangeBps(bars[n-1])
		m.RangeBps = preciseDecimal(r)
		if r.Cmp(maxRange) > 0 {
			m.Regime, m.Reason = "shock", "range_exceeded"
			return m, nil
		}
	}
	if len(short.Missing) > 0 {
		m.Reason = "missing_5m"
		return m, nil
	}
	if candleRangeBps(bars[vwapBars-1]).Cmp(maxRange) > 0 {
		m.Reason = "previous_shock"
		return m, nil
	}
	// At 12:00 the 11:55 check must use data through 11:00 only.
	// Give each check the same length of EMA history, even across that boundary.
	count := regimeHours
	if short.End.Equal(short.End.Truncate(time.Hour)) {
		count++
	}
	hourlyReq, err := candleRequest(candlesInput{
		Instrument: req.Instrument, Offline: req.Offline, Timeframes: []string{"1h"}, Limit: &count,
	}, req.AsOf)
	if err != nil {
		return m, err
	}
	hourly, err := s.loadCandles(ctx, hourlyReq)
	if err != nil {
		return m, err
	}
	hours := hourly.Series[0]
	if len(hours.Missing) > 0 {
		m.Reason = "missing_1h"
		return m, nil
	}
	for i, end := range []int{regimeHours, count} {
		check, ok := checkRegime(hours.Candles[end-regimeHours:end], bars[i:i+vwapBars])
		if !ok {
			m.Reason = "invalid_volume"
			return m, nil
		}
		m.Checks = append(m.Checks, check)
	}
	if m.Checks[0].Regime != m.Checks[1].Regime || m.Checks[1].Regime == "neutral" {
		m.Reason = "unconfirmed"
		return m, nil
	}
	m.Regime = m.Checks[1].Regime
	return m, nil
}

func candleRangeBps(bar ClosedCandle) *big.Rat {
	width := new(big.Rat).Sub(marketDecimal(bar.High), marketDecimal(bar.Low))
	return new(big.Rat).Quo(mul(width, big.NewRat(10000, 1)), marketDecimal(bar.Open))
}

// EMA starts at the simple average of the first period closes. Keep
// comparisons exact even when two values round to the same display price.
func hourlyEMA(hours []ClosedCandle, period int) *big.Rat {
	values := make([]*big.Rat, len(hours))
	for i, h := range hours {
		values[i] = marketDecimal(h.Close)
	}
	return emaLast(values, period)
}

func checkRegime(hours, bars []ClosedCandle) (regimeCheck, bool) {
	volume, turnover := new(big.Rat), new(big.Rat)
	for _, b := range bars {
		base, quote := marketDecimal(b.Volume), marketDecimal(b.VolumeUSDT)
		if base.Sign() != quote.Sign() {
			return regimeCheck{}, false
		}
		volume.Add(volume, base)
		turnover.Add(turnover, quote)
	}
	if volume.Sign() == 0 {
		return regimeCheck{}, false
	}
	vwap := new(big.Rat).Quo(turnover, volume)
	fast, slow := hourlyEMA(hours, 20), hourlyEMA(hours, 50)
	change := new(big.Rat).Sub(fast, hourlyEMA(hours[:len(hours)-3], 20))
	last := bars[len(bars)-1]
	direction := fast.Cmp(slow)
	regime := "neutral"
	if change.Sign() == direction && marketDecimal(last.Close).Cmp(vwap) == direction {
		switch direction {
		case 1:
			regime = "uptrend"
		case -1:
			regime = "downtrend"
		}
	}
	return regimeCheck{CloseTime: last.CloseTime, ClosePrice: last.Close, HourlyCloseTime: hours[len(hours)-1].CloseTime,
		EMA20: preciseDecimal(fast), EMA50: preciseDecimal(slow), Change: preciseDecimal(change), VWAP: preciseDecimal(vwap), Regime: regime}, true
}

// emaLast is the exact exponential average of the values, seeded with the
// mean of the first period ones: the regime compares it without rounding.
func emaLast(values []*big.Rat, period int) *big.Rat {
	mean := new(big.Rat)
	for _, v := range values[:period] {
		mean.Add(mean, v)
	}
	mean.Quo(mean, big.NewRat(int64(period), 1))
	alpha := big.NewRat(2, int64(period+1))
	for _, v := range values[period:] {
		delta := new(big.Rat).Sub(v, mean)
		mean.Add(mean, delta.Mul(delta, alpha))
	}
	return mean
}
