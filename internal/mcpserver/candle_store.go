package mcpserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"okx-mcp/internal/okx"
)

// The MCP caller cannot choose paths. Instrument and timeframe are validated
// before this point. Keep demo and production archives independent.
func candleDirectory(demo bool, instrument string) (string, error) {
	dir := strings.TrimSpace(os.Getenv("OKX_CANDLES_DIR"))
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return "", fmt.Errorf("set OKX_CANDLES_DIR for local history: %w", err)
		}
		dir = filepath.Join(base, "okx-mcp", "candles")
	}
	mode := "live"
	if demo {
		mode = "demo"
	}
	return filepath.Join(dir, mode, instrument), nil
}

const dayMS = int64(86400000)

type candleDays struct {
	dir   string
	step  int64
	bars  map[int64]okx.Candle
	dirty map[int64]bool
}

func (d *candleDays) path(day int64) string {
	return filepath.Join(d.dir, time.UnixMilli(day).UTC().Format(time.DateOnly)+".json")
}

// Load whole UTC days to preserve the parts outside the requested window
// during a merge. Only the slots within [start,end) reach the caller.
func loadCandleDays(dir string, series *CandleSeries) (*candleDays, error) {
	d := &candleDays{dir: filepath.Join(dir, series.Timeframe), step: candleSteps[series.Timeframe].Milliseconds(), bars: map[int64]okx.Candle{}, dirty: map[int64]bool{}}
	for day := series.Start.Truncate(24 * time.Hour).UnixMilli(); day < series.End.UnixMilli(); day += dayMS {
		raw, err := os.ReadFile(d.path(day))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("cannot read local candle history: %w", err)
		}
		var bars []okx.Candle
		if err = json.Unmarshal(raw, &bars); err != nil || bars == nil {
			return nil, fmt.Errorf("invalid local candle history for %s", time.UnixMilli(day).UTC().Format(time.DateOnly))
		}
		for _, bar := range bars {
			if !validCandle(bar, d.step) || bar.OpenMS < day || bar.OpenMS >= day+dayMS || d.bars[bar.OpenMS].Confirmed {
				return nil, fmt.Errorf("invalid or duplicate local candle at %d", bar.OpenMS)
			}
			d.bars[bar.OpenMS] = bar
		}
	}
	return d, nil
}

func (d *candleDays) add(bar okx.Candle) {
	d.bars[bar.OpenMS] = bar
	d.dirty[bar.OpenMS-bar.OpenMS%dayMS] = true
}

func (d *candleDays) save() error {
	for day := range d.dirty {
		var bars []okx.Candle
		for ts := day; ts < day+dayMS; ts += d.step {
			if bar, ok := d.bars[ts]; ok {
				bars = append(bars, bar)
			}
		}
		if err := writeCandleDay(d.path(day), bars); err != nil {
			return fmt.Errorf("cannot persist local candle history: %w", err)
		}
	}
	return nil
}

func writeCandleDay(path string, bars []okx.Candle) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".candles-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := json.NewEncoder(tmp).Encode(bars); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
