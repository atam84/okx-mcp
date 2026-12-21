package mcpserver

import (
	"context"
	"fmt"
	"math/big"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/portfolio"
)

type analysisInput struct {
	Instrument string `json:"instrument" jsonschema:"Spot USDT instrument, e.g. ETH-USDT"`
	Timeframe  string `json:"timeframe,omitempty" jsonschema:"1m, 5m (default), 1h, 4h, 1d (UTC days) or 1d_okx (OKX days closing at 16:00 UTC)"`
	Limit      *int   `json:"limit,omitempty" jsonschema:"consecutive closed candles, 50 to 600, default 120"`
	AsOf       string `json:"as_of,omitempty" jsonschema:"RFC 3339 cutoff, defaults to now"`
	Offline    bool   `json:"offline,omitempty" jsonschema:"read only the local candle cache"`
}

type AnalysisWindow struct {
	Instrument string    `json:"instrument"`
	Timeframe  string    `json:"timeframe"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	Count      int       `json:"count"`
	Last       string    `json:"last_close"`
	DailyClose string    `json:"daily_close_utc,omitempty" jsonschema:"daily timeframes only: 00:00 for 1d, 16:00 for 1d_okx"`
}

func (s *service) analysisCandles(ctx context.Context, in analysisInput) (AnalysisWindow, []ClosedCandle, error) {
	var zero AnalysisWindow
	if in.Timeframe == "" {
		in.Timeframe = "5m"
	}
	limit := 120
	if in.Limit != nil {
		limit = *in.Limit
	}
	if limit < 50 || limit > 600 {
		return zero, nil, fmt.Errorf("limit must be from 50 to 600")
	}
	req, err := candleRequest(candlesInput{Instrument: in.Instrument, Timeframes: []string{in.Timeframe}, Limit: &limit, AsOf: in.AsOf, Offline: in.Offline}, s.opts.Now())
	if err != nil {
		return zero, nil, err
	}
	data, err := s.loadCandles(ctx, req)
	if err != nil {
		return zero, nil, err
	}
	series := data.Series[0]
	if !data.Complete {
		return zero, nil, fmt.Errorf("missing %d closed candles, first gap at %s", len(series.Missing), series.Missing[0].Format(time.RFC3339))
	}
	return AnalysisWindow{Instrument: data.Instrument, Timeframe: series.Timeframe, Start: series.Start, End: series.End, Count: limit, Last: series.Candles[limit-1].Close, DailyClose: series.DailyClose}, series.Candles, nil
}

type SpotIndicators struct {
	Window    AnalysisWindow `json:"window"`
	RSI       string         `json:"rsi_14"`
	ATR       string         `json:"atr_14"`
	EMA20     string         `json:"ema_20"`
	EMA50     string         `json:"ema_50"`
	MACD      string         `json:"macd_12_26"`
	Signal    string         `json:"signal_9"`
	Histogram string         `json:"histogram"`
	Upper     string         `json:"bollinger_upper"`
	Middle    string         `json:"bollinger_middle"`
	Lower     string         `json:"bollinger_lower"`
}

func (s *service) getSpotIndicators(ctx context.Context, _ *mcp.CallToolRequest, in analysisInput) (*mcp.CallToolResult, SpotIndicators, error) {
	window, bars, err := s.analysisCandles(ctx, in)
	if err != nil {
		return nil, SpotIndicators{}, err
	}
	out := indicators(bars)
	out.Window = window
	return nil, out, nil
}

// Seed each EMA with its first full arithmetic mean. The signal line starts
// only once both price averages exist, so it has no zero-filled observations.
func emaSeries(values []*big.Rat, n int) []*big.Rat {
	sum := new(big.Rat)
	for _, v := range values[:n] {
		sum.Add(sum, v)
	}
	mean := sum.Quo(sum, big.NewRat(int64(n), 1))
	result := []*big.Rat{mean}
	alpha := big.NewRat(2, int64(n+1))
	for _, v := range values[n:] {
		delta := new(big.Rat).Sub(v, mean)
		mean = new(big.Rat).Add(mean, delta.Mul(delta, alpha))
		result = append(result, mean)
	}
	return result
}

func indicators(bars []ClosedCandle) SpotIndicators {
	closePrices := make([]*big.Rat, len(bars))
	gains, losses, atr := new(big.Rat), new(big.Rat), new(big.Rat)
	period := big.NewRat(14, 1)
	// Wilder's first observation uses the previous close, including for ATR.
	smooth := func(mean, x *big.Rat, i int) {
		if i > 14 {
			mean.Mul(mean, big.NewRat(13, 1))
		}
		mean.Add(mean, x)
		if i >= 14 {
			mean.Quo(mean, period)
		}
	}
	for i, b := range bars {
		closePrices[i] = marketDecimal(b.Close)
		if i == 0 {
			continue
		}
		prev := closePrices[i-1]
		delta := new(big.Rat).Sub(closePrices[i], prev)
		gain, loss := new(big.Rat), new(big.Rat)
		if delta.Sign() > 0 {
			gain.Set(delta)
		} else {
			loss.Neg(delta)
		}
		smooth(gains, gain, i)
		smooth(losses, loss, i)
		high, low := marketDecimal(b.High), marketDecimal(b.Low)
		if prev.Cmp(high) > 0 {
			high = prev
		}
		if prev.Cmp(low) < 0 {
			low = prev
		}
		smooth(atr, new(big.Rat).Sub(high, low), i)
	}
	rsi := big.NewRat(50, 1)
	if total := new(big.Rat).Add(gains, losses); total.Sign() > 0 {
		rsi.Quo(gains, total)
		rsi.Mul(rsi, big.NewRat(100, 1))
	}
	fast, slow := emaSeries(closePrices, 12), emaSeries(closePrices, 26)
	for i := range slow {
		slow[i] = new(big.Rat).Sub(fast[i+14], slow[i])
	}
	macd := slow[len(slow)-1]
	signals := emaSeries(slow, 9)
	signal := signals[len(signals)-1]
	// Population variance of the final 20 closes. Only the square root
	// requires approximation. Keep enough precision for small token prices.
	window := closePrices[len(closePrices)-20:]
	mean := emaSeries(window, 20)[0]
	variance := new(big.Rat)
	for _, x := range window {
		d := new(big.Rat).Sub(x, mean)
		variance.Add(variance, d.Mul(d, d))
	}
	variance.Quo(variance, big.NewRat(20, 1))
	root := new(big.Float).SetPrec(256).SetRat(variance)
	width, _ := root.Sqrt(root).Rat(nil)
	width.Mul(width, big.NewRat(2, 1))
	display := func(v *big.Rat) string { return portfolio.FormatDecimal(v, 24) }
	return SpotIndicators{
		RSI: display(rsi), ATR: display(atr), EMA20: display(emaLast(closePrices, 20)), EMA50: display(emaLast(closePrices, 50)),
		MACD: display(macd), Signal: display(signal), Histogram: display(new(big.Rat).Sub(macd, signal)),
		Middle: display(mean), Upper: display(new(big.Rat).Add(mean, width)), Lower: display(new(big.Rat).Sub(mean, width)),
	}
}

func emaLast(values []*big.Rat, period int) *big.Rat {
	line := emaSeries(values, period)
	return line[len(line)-1]
}
