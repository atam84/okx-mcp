package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/okx"
)

type candlesInput struct {
	Instrument string   `json:"instrument" jsonschema:"Spot USDT pair, e.g. BTC-USDT"`
	Timeframes []string `json:"timeframes,omitempty" jsonschema:"subset of 1m, 5m, 1h, 4h, 1d (UTC days closing at 00:00 UTC) and 1d_okx (OKX daily candles closing at 16:00 UTC); defaults to 1m, 5m and 1h"`
	Limit      *int     `json:"limit,omitempty" jsonschema:"number of closed periods per timeframe, default 20, maximum 600"`
	AsOf       string   `json:"as_of,omitempty" jsonschema:"RFC 3339 cutoff for all series, defaults to now, cannot be in the future"`
	Offline    bool     `json:"offline,omitempty" jsonschema:"only read local history, no exchange calls"`
}

type CandleHistory struct {
	Instrument string         `json:"instrument"`
	AsOf       time.Time      `json:"as_of"`
	Offline    bool           `json:"offline"`
	Limit      int            `json:"limit"`
	Complete   bool           `json:"complete" jsonschema:"false if any requested closed period is missing"`
	Series     []CandleSeries `json:"series"`
}

type CandleSeries struct {
	Timeframe  string         `json:"timeframe"`
	Start      time.Time      `json:"start" jsonschema:"first requested opening time, inclusive"`
	End        time.Time      `json:"end" jsonschema:"last requested closing time, exclusive for openings"`
	Candles    []ClosedCandle `json:"candles" jsonschema:"confirmed candles, ascending by open_time"`
	Missing    []time.Time    `json:"missing_open_times" jsonschema:"missing slots, including any unconfirmed bars, never interpolated"`
	DailyClose string         `json:"daily_close_utc,omitempty" jsonschema:"daily series only: the UTC time each candle closes, 00:00 for 1d and 16:00 for 1d_okx"`
}

type ClosedCandle struct {
	OpenTime   time.Time `json:"open_time"`
	CloseTime  time.Time `json:"close_time"`
	Open       string    `json:"open"`
	High       string    `json:"high"`
	Low        string    `json:"low"`
	Close      string    `json:"close"`
	Volume     string    `json:"volume" jsonschema:"quantity of the base asset"`
	VolumeUSDT string    `json:"volume_usdt" jsonschema:"turnover in USDT"`
	Confirmed  bool      `json:"confirmed"`
}

var candleSteps = map[string]time.Duration{"1m": time.Minute, "5m": 5 * time.Minute, "1h": time.Hour, "4h": 4 * time.Hour, "1d": 24 * time.Hour, "1d_okx": 24 * time.Hour}

// candleOffsets shifts a grid from the Unix epoch. The OKX default daily
// candle opens and closes at 16:00 UTC, midnight in Hong Kong.
var candleOffsets = map[string]time.Duration{"1d_okx": 16 * time.Hour}

// okxBars maps each timeframe to the OKX bar. 1d uses UTC days (1Dutc) and
// 1d_okx the OKX default 1D. The two never share a cache directory.
var okxBars = map[string]string{"1m": "1m", "5m": "5m", "1h": "1H", "4h": "4H", "1d": "1Dutc", "1d_okx": "1D"}

// onGrid reports whether ms opens a candle of the timeframe.
func onGrid(ms int64, frame string) bool {
	step, offset := candleSteps[frame].Milliseconds(), candleOffsets[frame].Milliseconds()
	return ms > 0 && step > 0 && (ms-offset)%step == 0
}

func candleRequest(in candlesInput, now time.Time) (CandleHistory, error) {
	out := CandleHistory{Instrument: strings.ToUpper(strings.TrimSpace(in.Instrument)), AsOf: now.UTC(), Offline: in.Offline, Limit: 20, Complete: true}
	if !spotUSDTPair.MatchString(out.Instrument) || out.Instrument == "USDT-USDT" {
		return out, fmt.Errorf("instrument must be a Spot USDT pair such as BTC-USDT")
	}
	if in.Limit != nil {
		out.Limit = *in.Limit
	}
	if out.Limit < 1 || out.Limit > 600 {
		return out, fmt.Errorf("limit must be between 1 and 600")
	}
	if in.AsOf != "" {
		at, err := time.Parse(time.RFC3339, in.AsOf)
		if err != nil || at.After(now) {
			return out, fmt.Errorf("as_of must be an RFC 3339 timestamp no later than now")
		}
		out.AsOf = at.UTC()
	}
	if in.Timeframes == nil {
		in.Timeframes = []string{"1m", "5m", "1h"}
	}
	if len(in.Timeframes) == 0 || len(in.Timeframes) > len(candleSteps) {
		return out, fmt.Errorf("choose one to six timeframes")
	}
	seen := map[string]bool{}
	for _, raw := range in.Timeframes {
		frame := strings.ToLower(strings.TrimSpace(raw))
		step, ok := candleSteps[frame]
		if !ok || seen[frame] {
			return out, fmt.Errorf("use distinct timeframes from 1m, 5m, 1h, 4h, 1d, 1d_okx")
		}
		seen[frame] = true
		// Freeze a single clock before any I/O. A 12:37 decision can see
		// the hourly close at 12:00 and the five-minute close at 12:35.
		offset := candleOffsets[frame]
		end := out.AsOf.Add(-offset).Truncate(step).Add(offset)
		start := end.Add(-time.Duration(out.Limit) * step)
		if start.UnixMilli() <= 0 {
			return out, fmt.Errorf("as_of is too early for this window")
		}
		series := CandleSeries{Timeframe: frame, Start: start, End: end, Candles: []ClosedCandle{}, Missing: []time.Time{}}
		if step == 24*time.Hour {
			series.DailyClose = end.Format("15:04")
		}
		out.Series = append(out.Series, series)
	}
	return out, nil
}

func (s *service) getCandles(ctx context.Context, _ *mcp.CallToolRequest, in candlesInput) (*mcp.CallToolResult, CandleHistory, error) {
	out, err := candleRequest(in, s.opts.Now())
	if err != nil {
		return nil, CandleHistory{}, err
	}
	out, err = s.loadCandles(ctx, out)
	return nil, out, err
}

// loadCandles fills a validated request without taking a new clock reading.
func (s *service) loadCandles(ctx context.Context, out CandleHistory) (CandleHistory, error) {
	dir, err := candleDirectory(s.opts.Demo, out.Instrument)
	if err != nil {
		return CandleHistory{}, err
	}
	s.candleMu.Lock()
	defer s.candleMu.Unlock()
	for i := range out.Series {
		if err := ctx.Err(); err != nil {
			return CandleHistory{}, err
		}
		series := &out.Series[i]
		data, err := loadCandleDays(dir, series)
		if err != nil {
			return CandleHistory{}, err
		}
		if !out.Offline {
			if err := s.fillCandles(ctx, out.Instrument, series, data); err != nil {
				return CandleHistory{}, fmt.Errorf("%s %s: %w", out.Instrument, series.Timeframe, err)
			}
			if err := data.save(); err != nil {
				return CandleHistory{}, err
			}
		}
		step := candleSteps[series.Timeframe]
		for at := series.Start; at.Before(series.End); at = at.Add(step) {
			bar, ok := data.bars[at.UnixMilli()]
			if !ok {
				series.Missing = append(series.Missing, at)
				out.Complete = false
				continue
			}
			series.Candles = append(series.Candles, ClosedCandle{
				OpenTime: at, CloseTime: at.Add(step), Open: bar.Open, High: bar.High, Low: bar.Low, Close: bar.Close,
				Volume: bar.Volume, VolumeUSDT: bar.QuoteVolume, Confirmed: bar.Confirmed,
			})
		}
	}
	return out, nil
}

func validCandle(bar okx.Candle, frame string) bool {
	if !bar.Confirmed || !onGrid(bar.OpenMS, frame) {
		return false
	}
	o, h, l, c := marketDecimal(bar.Open), marketDecimal(bar.High), marketDecimal(bar.Low), marketDecimal(bar.Close)
	return o != nil && h != nil && l != nil && c != nil && l.Sign() > 0 &&
		l.Cmp(o) <= 0 && l.Cmp(c) <= 0 && h.Cmp(o) >= 0 && h.Cmp(c) >= 0 &&
		marketDecimal(bar.Volume) != nil && marketDecimal(bar.QuoteVolume) != nil
}

func (s *service) fillCandles(ctx context.Context, instrument string, series *CandleSeries, data *candleDays) error {
	step := candleSteps[series.Timeframe].Milliseconds()
	first, after := series.Start.UnixMilli(), series.End.UnixMilli()
	// Narrow the range to missing slots. A repeated query for the same
	// closed window makes no request, and a rolling window only needs its tail.
	for first < after && data.bars[first].Confirmed {
		first += step
	}
	for first < after && data.bars[after-step].Confirmed {
		after -= step
	}
	frame := okxBars[series.Timeframe]
	for page := 0; after > first && page < 10; page++ {
		if page > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(s.opts.pageDelay):
			}
		}
		rows, err := s.ex.HistoryCandles(ctx, instrument, frame, after, min(300, int((after-first)/step)))
		if err != nil {
			return err
		}
		oldest := after
		for _, bar := range rows {
			if !onGrid(bar.OpenMS, series.Timeframe) {
				return fmt.Errorf("unaligned candle timestamp %d", bar.OpenMS)
			}
			oldest = min(oldest, bar.OpenMS)
			if !bar.Confirmed || bar.OpenMS < first || bar.OpenMS >= series.End.UnixMilli() {
				continue
			}
			if !validCandle(bar, series.Timeframe) {
				return fmt.Errorf("invalid OHLCV at %d", bar.OpenMS)
			}
			if prev, ok := data.bars[bar.OpenMS]; ok {
				if prev != bar {
					return fmt.Errorf("conflicting candles at %d", bar.OpenMS)
				}
				continue
			}
			data.add(bar)
		}
		// Empty page or repeated cursor. Missing slots stay explicit.
		if oldest >= after {
			break
		}
		after = oldest
	}
	return nil
}
