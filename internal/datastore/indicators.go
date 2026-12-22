package datastore

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/indicators"
	"okx-mcp/internal/okx"
)

func checkIndicators(inst, frame string) error {
	if err := checkSeries(inst, frame); err != nil {
		return err
	}
	if !slices.Contains(indicators.Frames, frame) {
		return fmt.Errorf("no indicators for %s: use 5m, 1h, 4h, 1d or 1d_okx", frame)
	}
	return nil
}

// bars reads the stored candles opening in [from, to), oldest first.
func (s *Store) bars(ctx context.Context, inst, frame string, from, to int64) ([]indicators.Bar, error) {
	var out []indicators.Bar
	err := s.EachCandle(ctx, inst, frame, from, to, func(c okx.Candle) error {
		b := indicators.Bar{OpenMS: c.OpenMS}
		for _, f := range []struct {
			to   *float64
			text string
		}{{&b.High, c.High}, {&b.Low, c.Low}, {&b.Close, c.Close}, {&b.VolumeUSDT, c.QuoteVolume}} {
			v, err := strconv.ParseFloat(f.text, 64)
			if err != nil {
				return fmt.Errorf("invalid stored candle %s %s at %d: run okx-mcp data verify", inst, frame, c.OpenMS)
			}
			*f.to = v
		}
		out = append(out, b)
		return nil
	})
	return out, err
}

// compute returns the points of list opening at or after from that have a
// full window of consecutive candles and that skip does not hold.
func compute(list []indicators.Bar, from, step int64, skip map[int64]bool) []indicators.Point {
	var out []indicators.Point
	run := 0
	for i, b := range list {
		if i > 0 && b.OpenMS-list[i-1].OpenMS == step {
			run++
		} else {
			run = 1
		}
		if b.OpenMS < from || run < indicators.Window || skip[b.OpenMS] {
			continue
		}
		if v, ok := indicators.At(list[i+1-indicators.Window : i+1]); ok {
			out = append(out, indicators.Point{OpenMS: b.OpenMS, Close: b.Close, Values: v})
		}
	}
	return out
}

const indicatorColumns = "rsi_14,atr_14,ema_20,ema_50,sma_20,sma_50,sma_200,macd,macd_signal,bollinger_upper,bollinger_lower,volume_ratio_20"

// UpdateIndicators computes and stores the missing indicators of the
// candles opening in [from, to). Candles never change, so neither does a
// stored value; one computed by other formulas is replaced. A candle
// without a full window of consecutive candles stays without indicators.
func (s *Store) UpdateIndicators(ctx context.Context, inst, frame string, from, to int64) (int, error) {
	if err := checkIndicators(inst, frame); err != nil {
		return 0, err
	}
	var first *int64
	if err := s.db.QueryRowContext(ctx, `SELECT min(open_ms) FROM candles c WHERE inst=? AND tf=? AND open_ms>=? AND open_ms<?
 AND NOT EXISTS(SELECT 1 FROM indicators i WHERE i.inst=c.inst AND i.tf=c.tf AND i.open_ms=c.open_ms AND i.version=?)`,
		inst, frame, from, to, indicators.Version).Scan(&first); err != nil || first == nil {
		return 0, err
	}
	have := map[int64]bool{}
	rows, err := s.db.QueryContext(ctx, "SELECT open_ms FROM indicators WHERE inst=? AND tf=? AND open_ms>=? AND open_ms<? AND version=?", inst, frame, *first, to, indicators.Version)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var at int64
		if err := rows.Scan(&at); err != nil {
			return 0, err
		}
		have[at] = true
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	step := bars.Steps[frame].Milliseconds()
	list, err := s.bars(ctx, inst, frame, *first-(indicators.Window-1)*step, to)
	if err != nil {
		return 0, err
	}
	points := compute(list, *first, step, have)
	return len(points), s.putIndicators(ctx, inst, frame, points)
}

func (s *Store) putIndicators(ctx context.Context, inst, frame string, points []indicators.Point) error {
	if len(points) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	insert, err := tx.PrepareContext(ctx, "INSERT OR REPLACE INTO indicators(inst,tf,open_ms,version,"+indicatorColumns+") VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)")
	if err != nil {
		return err
	}
	defer insert.Close()
	for _, p := range points {
		if _, err := insert.ExecContext(ctx, inst, frame, p.OpenMS, indicators.Version, p.RSI14, p.ATR14, p.EMA20, p.EMA50, p.SMA20, p.SMA50, p.SMA200,
			p.MACD, p.MACDSignal, p.BollingerUpper, p.BollingerLower, p.VolumeRatio20); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RebuildIndicators computes every indicator of a series again and drops
// those of other formulas. A value whose older candles were pruned cannot
// be computed again and is kept.
func (s *Store) RebuildIndicators(ctx context.Context, inst, frame string) (int, error) {
	if err := checkIndicators(inst, frame); err != nil {
		return 0, err
	}
	list, err := s.bars(ctx, inst, frame, 0, 1<<62)
	if err != nil {
		return 0, err
	}
	points := compute(list, 0, bars.Steps[frame].Milliseconds(), nil)
	if err := s.putIndicators(ctx, inst, frame, points); err != nil {
		return 0, err
	}
	_, err = s.db.ExecContext(ctx, "DELETE FROM indicators WHERE inst=? AND tf=? AND version<>?", inst, frame, indicators.Version)
	return len(points), err
}

// Indicators returns the candles opening in [from, to) that have
// indicators, oldest first: the stored values, and those the stored candles
// allow to compute, which are not written.
func (s *Store) Indicators(ctx context.Context, inst, frame string, from, to int64) ([]indicators.Point, error) {
	if err := checkIndicators(inst, frame); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT i.open_ms,c.close,`+indicatorColumns+` FROM indicators i JOIN candles c USING(inst,tf,open_ms)
 WHERE i.inst=? AND i.tf=? AND i.open_ms>=? AND i.open_ms<? AND i.version=? ORDER BY i.open_ms`, inst, frame, from, to, indicators.Version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []indicators.Point
	have := map[int64]bool{}
	for rows.Next() {
		var p indicators.Point
		var text string
		if err := rows.Scan(&p.OpenMS, &text, &p.RSI14, &p.ATR14, &p.EMA20, &p.EMA50, &p.SMA20, &p.SMA50, &p.SMA200, &p.MACD, &p.MACDSignal,
			&p.BollingerUpper, &p.BollingerLower, &p.VolumeRatio20); err != nil {
			return nil, err
		}
		if p.Close, err = strconv.ParseFloat(text, 64); err != nil {
			return nil, err
		}
		p.MACDHistogram = p.MACD - p.MACDSignal
		have[p.OpenMS] = true
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	step := bars.Steps[frame].Milliseconds()
	list, err := s.bars(ctx, inst, frame, from-(indicators.Window-1)*step, to)
	if err != nil {
		return nil, err
	}
	out = append(out, compute(list, from, step, have)...)
	slices.SortFunc(out, func(a, b indicators.Point) int { return cmp.Compare(a.OpenMS, b.OpenMS) })
	return out, nil
}

// ClosedBars returns the stored candles opening in [from, to) when none is
// missing, else nil.
func (s *Store) ClosedBars(ctx context.Context, inst, frame string, from, to int64) ([]indicators.Bar, error) {
	if err := checkSeries(inst, frame); err != nil {
		return nil, err
	}
	list, err := s.bars(ctx, inst, frame, from, to)
	if err != nil || int64(len(list)) != (to-from)/bars.Steps[frame].Milliseconds() {
		return nil, err
	}
	return list, nil
}

// IndicatorCounts sums up the stored indicators.
type IndicatorCounts struct {
	Rows     int64 `json:"rows"`
	Series   int64 `json:"series"`
	Version  int   `json:"formula_version"`
	Outdated int64 `json:"outdated,omitempty"`
}

// IndicatorTotals counts the stored indicators.
func (s *Store) IndicatorTotals(ctx context.Context) (IndicatorCounts, error) {
	c := IndicatorCounts{Version: indicators.Version}
	err := s.db.QueryRowContext(ctx, `SELECT count(*), (SELECT count(*) FROM (SELECT DISTINCT inst,tf FROM indicators)), coalesce(sum(version<>?),0) FROM indicators`,
		indicators.Version).Scan(&c.Rows, &c.Series, &c.Outdated)
	return c, err
}
