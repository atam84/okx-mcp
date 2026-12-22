// Package bars defines the candle grids shared by the MCP server, the local
// data store and the daemon, and fetches missing confirmed candles from OKX.
package bars

import (
	"context"
	"fmt"
	"math/big"
	"regexp"
	"time"

	"okx-mcp/internal/okx"
)

// Steps lists the supported timeframes.
var Steps = map[string]time.Duration{"1m": time.Minute, "5m": 5 * time.Minute, "1h": time.Hour, "4h": 4 * time.Hour, "1d": 24 * time.Hour, "1d_okx": 24 * time.Hour}

// Offsets shifts a grid from the Unix epoch. The OKX default daily candle
// opens and closes at 16:00 UTC, midnight in Hong Kong.
var Offsets = map[string]time.Duration{"1d_okx": 16 * time.Hour}

// OKX maps each timeframe to the OKX bar. 1d uses UTC days (1Dutc) and 1d_okx
// the OKX default 1D. The two are never stored together.
var OKX = map[string]string{"1m": "1m", "5m": "5m", "1h": "1H", "4h": "4H", "1d": "1Dutc", "1d_okx": "1D"}

// Order lists the timeframes from the shortest.
var Order = []string{"1m", "5m", "1h", "4h", "1d", "1d_okx"}

// SpotUSDT matches the instruments whose candles can be stored.
var SpotUSDT = regexp.MustCompile(`^[A-Z0-9]{1,30}-USDT$`)

var plain = regexp.MustCompile(`^[0-9]{1,20}(\.[0-9]{1,20})?$`)

// OnGrid reports whether ms opens a candle of the timeframe.
func OnGrid(ms int64, frame string) bool {
	step, offset := Steps[frame].Milliseconds(), Offsets[frame].Milliseconds()
	return ms > 0 && step > 0 && (ms-offset)%step == 0
}

// LastClose returns the closing time of the last period closed at t.
func LastClose(t time.Time, frame string) time.Time {
	offset := Offsets[frame]
	return t.Add(-offset).Truncate(Steps[frame]).Add(offset)
}

func number(text string) *big.Rat {
	if !plain.MatchString(text) {
		return nil
	}
	n, _ := new(big.Rat).SetString(text)
	return n
}

// Valid accepts confirmed, aligned candles with consistent plain decimals.
func Valid(bar okx.Candle, frame string) bool {
	if !bar.Confirmed || !OnGrid(bar.OpenMS, frame) {
		return false
	}
	o, h, l, c := number(bar.Open), number(bar.High), number(bar.Low), number(bar.Close)
	return o != nil && h != nil && l != nil && c != nil && l.Sign() > 0 &&
		l.Cmp(o) <= 0 && l.Cmp(c) <= 0 && h.Cmp(o) >= 0 && h.Cmp(c) >= 0 &&
		number(bar.Volume) != nil && number(bar.QuoteVolume) != nil
}

// Fetcher reads one page of OKX history candles.
type Fetcher interface {
	HistoryCandles(ctx context.Context, instID, bar string, after int64, limit int) ([]okx.Candle, error)
}

// ConflictError is a confirmed candle that differs from the stored one. The
// stored candle is kept; the caller records the conflict.
type ConflictError struct {
	Stored, Received okx.Candle
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("conflicting candles at %d", e.Received.OpenMS)
}

// Fill fetches the confirmed candles of [first, end) missing from have,
// newest first, and returns them without changing have. Only the missing
// edges are requested: a window that is already complete makes no request,
// and a rolling window only needs its tail. Slots OKX does not return stay
// missing. maxPages bounds the requests; pause is called between pages.
func Fill(ctx context.Context, ex Fetcher, instrument, frame string, first, end int64, have map[int64]okx.Candle, maxPages int, pause func(context.Context) error) ([]okx.Candle, error) {
	step := Steps[frame].Milliseconds()
	bar, ok := OKX[frame]
	if !ok || step == 0 {
		return nil, fmt.Errorf("unsupported timeframe %q", frame)
	}
	after := end
	for first < after && have[first].Confirmed {
		first += step
	}
	for first < after && have[after-step].Confirmed {
		after -= step
	}
	var added []okx.Candle
	seen := map[int64]okx.Candle{}
	for page := 0; after > first && page < maxPages; page++ {
		if page > 0 && pause != nil {
			if err := pause(ctx); err != nil {
				return nil, err
			}
		}
		rows, err := ex.HistoryCandles(ctx, instrument, bar, after, int(min(300, (after-first)/step)))
		if err != nil {
			return nil, err
		}
		oldest := after
		for _, c := range rows {
			if !OnGrid(c.OpenMS, frame) {
				return nil, fmt.Errorf("unaligned candle timestamp %d", c.OpenMS)
			}
			oldest = min(oldest, c.OpenMS)
			if !c.Confirmed || c.OpenMS < first || c.OpenMS >= end {
				continue
			}
			if !Valid(c, frame) {
				return nil, fmt.Errorf("invalid OHLCV at %d", c.OpenMS)
			}
			prev, ok := have[c.OpenMS]
			if !ok {
				prev, ok = seen[c.OpenMS]
			}
			if ok {
				if prev != c {
					return nil, &ConflictError{Stored: prev, Received: c}
				}
				continue
			}
			seen[c.OpenMS] = c
			added = append(added, c)
		}
		// Empty page or repeated cursor. Missing slots stay explicit.
		if oldest >= after {
			break
		}
		after = oldest
	}
	return added, nil
}
