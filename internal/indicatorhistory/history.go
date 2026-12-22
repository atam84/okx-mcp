// Package indicatorhistory reads the indicators of a series over time: the
// values the data store keeps, completed from its candles and, when they are
// missing, from OKX's public ones.
package indicatorhistory

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/indicators"
	"okx-mcp/internal/marketdata"
)

// MaxLimit is the most candles one report holds.
const MaxLimit = 500

// Request selects a series. Price, when positive, is the last traded price
// and adds the values of the candle in progress.
type Request struct {
	Instrument, Timeframe string
	Limit                 int
	AsOf                  time.Time
	Offline               bool
	Price                 float64
}

// Row is one closed candle with its indicators.
type Row struct {
	OpenTime  string  `json:"open_time"`
	CloseTime string  `json:"close_time"`
	Close     float64 `json:"close"`
	indicators.Values
}

// Signal is a crossing, dated by the close of the candle that made it.
type Signal struct {
	Time string `json:"time" jsonschema:"close of the candle that made the crossing"`
	Kind string `json:"kind"`
}

// Current is the candle in progress, valued as if it closed now.
type Current struct {
	OpenTime string  `json:"open_time"`
	Price    float64 `json:"price"`
	indicators.Values
}

// Report is the answer to a Request.
type Report struct {
	Instrument string   `json:"instrument"`
	Timeframe  string   `json:"timeframe"`
	DailyClose string   `json:"daily_close_utc,omitempty" jsonschema:"daily timeframes only: 00:00 for 1d, 16:00 for 1d_okx"`
	End        string   `json:"end" jsonschema:"close of the last candle asked for"`
	Rows       []Row    `json:"rows" jsonschema:"closed candles, oldest first"`
	Missing    int      `json:"missing" jsonschema:"candles asked for without 250 consecutive stored candles behind them"`
	Signals    []Signal `json:"signals" jsonschema:"crossings within the rows, oldest first"`
	Current    *Current `json:"current,omitempty" jsonschema:"provisional values of the candle in progress, never stored: they change until it closes"`
	Version    int      `json:"formula_version"`
	Notes      []string `json:"notes,omitempty"`
}

func stamp(ms int64) string { return time.UnixMilli(ms).UTC().Format(time.RFC3339) }

// Read answers a request from the store of sup, asking OKX only for missing
// candles, and never writes an indicator.
func Read(ctx context.Context, sup marketdata.Supplier, req Request) (Report, error) {
	var r Report
	req.Instrument, req.Timeframe = strings.ToUpper(strings.TrimSpace(req.Instrument)), strings.ToLower(strings.TrimSpace(req.Timeframe))
	if req.Timeframe == "" {
		req.Timeframe = "1h"
	}
	if !bars.SpotUSDT.MatchString(req.Instrument) || req.Instrument == "USDT-USDT" {
		return r, errors.New("instrument must be a Spot USDT pair such as BTC-USDT")
	}
	if !slices.Contains(indicators.Frames, req.Timeframe) {
		return r, fmt.Errorf("timeframe must be one of %s", strings.Join(indicators.Frames, ", "))
	}
	if req.Limit < 1 || req.Limit > MaxLimit {
		return r, fmt.Errorf("limit must be 1 to %d", MaxLimit)
	}
	now := sup.Now()
	if req.AsOf.IsZero() {
		req.AsOf = now
	}
	if req.AsOf.After(now) {
		return r, errors.New("as_of must not be in the future")
	}
	step := bars.Steps[req.Timeframe]
	end := bars.LastClose(req.AsOf, req.Timeframe)
	from := end.Add(-time.Duration(req.Limit) * step)
	r = Report{Instrument: req.Instrument, Timeframe: req.Timeframe, End: end.UTC().Format(time.RFC3339), Rows: []Row{}, Signals: []Signal{}, Version: indicators.Version}
	switch req.Timeframe {
	case "1d":
		r.DailyClose = "00:00"
	case "1d_okx":
		r.DailyClose = "16:00"
	}
	store, err := sup.Store(ctx)
	if err != nil {
		return r, err
	}
	// One candle more, so that the first row's crossings are seen.
	read := func() ([]indicators.Point, error) {
		return store.Indicators(ctx, req.Instrument, req.Timeframe, from.Add(-step).UnixMilli(), end.UnixMilli())
	}
	points, err := read()
	if err != nil {
		return r, err
	}
	if len(points) <= req.Limit && !req.Offline {
		_, note, err := sup.Window(ctx, req.Instrument, req.Timeframe, req.Limit+indicators.Window, req.AsOf, false)
		if err != nil {
			return r, err
		}
		if note != "" {
			r.Notes = append(r.Notes, note)
		}
		if points, err = read(); err != nil {
			return r, err
		}
	}
	for _, p := range points {
		if p.OpenMS >= from.UnixMilli() {
			r.Rows = append(r.Rows, Row{OpenTime: stamp(p.OpenMS), CloseTime: stamp(p.OpenMS + step.Milliseconds()), Close: p.Close, Values: indicators.Rounded(p.Values)})
		}
	}
	r.Missing = req.Limit - len(r.Rows)
	for _, s := range indicators.Signals(points, step.Milliseconds()) {
		if s.OpenMS >= from.UnixMilli() {
			r.Signals = append(r.Signals, Signal{Time: stamp(s.OpenMS + step.Milliseconds()), Kind: s.Kind})
		}
	}
	if req.Price > 0 {
		closed, err := store.ClosedBars(ctx, req.Instrument, req.Timeframe, end.Add(-(indicators.Window-1)*step).UnixMilli(), end.UnixMilli())
		if err != nil {
			return r, err
		}
		if v, ok := indicators.Provisional(closed, req.Price); ok {
			r.Current = &Current{OpenTime: stamp(end.UnixMilli()), Price: req.Price, Values: indicators.Rounded(v)}
		} else {
			r.Notes = append(r.Notes, "not enough consecutive candles for the candle in progress")
		}
	}
	return r, nil
}
