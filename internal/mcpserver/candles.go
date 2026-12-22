package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/localdata"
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
	Fetched    int            `json:"fetched_candles" jsonschema:"candles downloaded from OKX by this call; 0 means the whole window came from the local data store"`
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

// The grids live in package bars, shared with the data store and the daemon.
var candleSteps = bars.Steps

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
		end := bars.LastClose(out.AsOf, frame)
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
// It reads the local data store first and asks OKX only for missing slots,
// then stores them for every later caller, including other processes.
func (s *service) loadCandles(ctx context.Context, out CandleHistory) (CandleHistory, error) {
	s.candleMu.Lock()
	defer s.candleMu.Unlock()
	store, err := s.dataStore(ctx)
	if err != nil {
		return CandleHistory{}, err
	}
	for i := range out.Series {
		if err := ctx.Err(); err != nil {
			return CandleHistory{}, err
		}
		series := &out.Series[i]
		if err := s.importLegacy(ctx, store, out.Instrument, series.Timeframe); err != nil {
			return CandleHistory{}, err
		}
		first, end := series.Start.UnixMilli(), series.End.UnixMilli()
		have, err := store.Candles(ctx, out.Instrument, series.Timeframe, first, end)
		if err != nil {
			return CandleHistory{}, err
		}
		if !out.Offline {
			if err := s.fillCandles(ctx, store, out.Instrument, series, have); err != nil {
				return CandleHistory{}, fmt.Errorf("%s %s: %w", out.Instrument, series.Timeframe, err)
			}
		}
		step := candleSteps[series.Timeframe]
		for at := series.Start; at.Before(series.End); at = at.Add(step) {
			bar, ok := have[at.UnixMilli()]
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

// dataStore opens the store on first use and keeps it for the server's life.
// The candles and the order journal share it.
func (s *service) dataStore(ctx context.Context) (*datastore.Store, error) {
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	if s.store != nil {
		return s.store, nil
	}
	store, err := datastore.Open(ctx, s.opts.DataDir, s.opts.Demo, true)
	if err != nil {
		return nil, fmt.Errorf("local data store unavailable: %w", err)
	}
	s.store = store
	return store, nil
}

// importLegacy copies the JSON day files of the cache used before the data
// store, once per series. The files are only read and stay in place.
func (s *service) importLegacy(ctx context.Context, store *datastore.Store, instrument, frame string) error {
	key := instrument + " " + frame
	if s.legacyDone[key] {
		return nil
	}
	done, err := store.ImportedLegacy(ctx, instrument, frame)
	if err != nil {
		return err
	}
	if cache, err := localdata.MarketCache("candles", s.opts.Demo); !done && err == nil {
		if st, err := os.Stat(filepath.Join(cache, instrument, frame)); err == nil && st.IsDir() {
			if _, err := store.ImportLegacySeries(ctx, cache, instrument, frame, s.opts.Now()); err != nil {
				return fmt.Errorf("cannot import the local candle cache: %w", err)
			}
		}
	}
	s.legacyDone[key] = true
	return nil
}

func (s *service) fillCandles(ctx context.Context, store *datastore.Store, instrument string, series *CandleSeries, have map[int64]okx.Candle) error {
	pause := func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.opts.pageDelay):
			return nil
		}
	}
	fresh, err := bars.Fill(ctx, s.ex, instrument, series.Timeframe, series.Start.UnixMilli(), series.End.UnixMilli(), have, 10, pause)
	var conflict *bars.ConflictError
	if errors.As(err, &conflict) {
		// Keep the stored candle and leave a trace for data verify.
		if _, stored := have[conflict.Received.OpenMS]; stored {
			_ = store.RecordConflict(ctx, instrument, series.Timeframe, conflict.Stored, conflict.Received, "okx", s.opts.Now())
		}
		return err
	}
	if err != nil {
		return err
	}
	_, conflicts, err := store.PutCandles(ctx, instrument, series.Timeframe, fresh, "okx", s.opts.Now())
	if err != nil {
		return fmt.Errorf("cannot persist local candle history: %w", err)
	}
	if len(conflicts) > 0 {
		return &bars.ConflictError{Stored: conflicts[0].Stored, Received: conflicts[0].Received}
	}
	for _, c := range fresh {
		have[c.OpenMS] = c
	}
	series.Fetched = len(fresh)
	return nil
}
