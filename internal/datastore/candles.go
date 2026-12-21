package datastore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/okx"
)

func checkSeries(inst, frame string) error {
	if !bars.SpotUSDT.MatchString(inst) || inst == "USDT-USDT" {
		return fmt.Errorf("invalid Spot USDT pair %q", inst)
	}
	if _, ok := bars.Steps[frame]; !ok {
		return fmt.Errorf("invalid timeframe %q", frame)
	}
	return nil
}

// Candles returns the stored candles opening in [from, to).
func (s *Store) Candles(ctx context.Context, inst, frame string, from, to int64) (map[int64]okx.Candle, error) {
	if err := checkSeries(inst, frame); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT open_ms,open,high,low,close,volume,quote_volume FROM candles
 WHERE inst=? AND tf=? AND open_ms>=? AND open_ms<? ORDER BY open_ms`, inst, frame, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]okx.Candle{}
	for rows.Next() {
		c := okx.Candle{Confirmed: true}
		if err := rows.Scan(&c.OpenMS, &c.Open, &c.High, &c.Low, &c.Close, &c.Volume, &c.QuoteVolume); err != nil {
			return nil, err
		}
		if !bars.Valid(c, frame) {
			return nil, fmt.Errorf("invalid stored candle %s %s at %d: run okx-mcp data verify", inst, frame, c.OpenMS)
		}
		out[c.OpenMS] = c
	}
	return out, rows.Err()
}

// Conflict is a confirmed candle received with values that differ from the
// stored one. The stored candle is never replaced.
type Conflict struct {
	Instrument string     `json:"instrument"`
	Timeframe  string     `json:"timeframe"`
	OpenTime   time.Time  `json:"open_time"`
	Stored     okx.Candle `json:"stored"`
	Received   okx.Candle `json:"received"`
	Source     string     `json:"source"`
	SeenAt     time.Time  `json:"seen_at"`
}

// PutCandles adds confirmed candles in one transaction. A slot already stored
// with the same values is skipped; one with other values is kept, recorded
// as a conflict and returned. Invalid candles reject the whole batch.
func (s *Store) PutCandles(ctx context.Context, inst, frame string, list []okx.Candle, source string, now time.Time) (int, []Conflict, error) {
	if err := checkSeries(inst, frame); err != nil {
		return 0, nil, err
	}
	for _, c := range list {
		if !bars.Valid(c, frame) {
			return 0, nil, fmt.Errorf("invalid candle %s %s at %d", inst, frame, c.OpenMS)
		}
	}
	if len(list) == 0 {
		return 0, nil, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()
	insert, err := tx.PrepareContext(ctx, `INSERT INTO candles(inst,tf,open_ms,open,high,low,close,volume,quote_volume,stored_ms)
 VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(inst,tf,open_ms) DO NOTHING`)
	if err != nil {
		return 0, nil, err
	}
	defer insert.Close()
	added := 0
	var conflicts []Conflict
	for _, c := range list {
		res, err := insert.ExecContext(ctx, inst, frame, c.OpenMS, c.Open, c.High, c.Low, c.Close, c.Volume, c.QuoteVolume, now.UnixMilli())
		if err != nil {
			return 0, nil, err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			added++
			continue
		}
		prev := okx.Candle{Confirmed: true}
		err = tx.QueryRowContext(ctx, `SELECT open_ms,open,high,low,close,volume,quote_volume FROM candles WHERE inst=? AND tf=? AND open_ms=?`, inst, frame, c.OpenMS).
			Scan(&prev.OpenMS, &prev.Open, &prev.High, &prev.Low, &prev.Close, &prev.Volume, &prev.QuoteVolume)
		if err != nil {
			return 0, nil, err
		}
		if prev != c {
			conflict := Conflict{Instrument: inst, Timeframe: frame, OpenTime: time.UnixMilli(c.OpenMS).UTC(), Stored: prev, Received: c, Source: source, SeenAt: now.UTC()}
			if err = recordConflict(ctx, tx, conflict); err != nil {
				return 0, nil, err
			}
			conflicts = append(conflicts, conflict)
		}
	}
	return added, conflicts, tx.Commit()
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func recordConflict(ctx context.Context, db execer, c Conflict) error {
	stored, err := json.Marshal(c.Stored)
	if err != nil {
		return err
	}
	received, err := json.Marshal(c.Received)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO candle_conflicts(inst,tf,open_ms,stored,received,source,seen_ms) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(inst,tf,open_ms,received) DO NOTHING`, c.Instrument, c.Timeframe, c.OpenTime.UnixMilli(), string(stored), string(received), c.Source, c.SeenAt.UnixMilli())
	return err
}

// RecordConflict keeps a conflict found before writing, for data verify.
func (s *Store) RecordConflict(ctx context.Context, inst, frame string, stored, received okx.Candle, source string, now time.Time) error {
	if err := checkSeries(inst, frame); err != nil {
		return err
	}
	return recordConflict(ctx, s.db, Conflict{Instrument: inst, Timeframe: frame, OpenTime: time.UnixMilli(received.OpenMS).UTC(), Stored: stored, Received: received, Source: source, SeenAt: now.UTC()})
}

// Conflicts lists the recorded conflicts, oldest first, up to limit.
func (s *Store) Conflicts(ctx context.Context, limit int) ([]Conflict, int, error) {
	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM candle_conflicts").Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT inst,tf,open_ms,stored,received,source,seen_ms FROM candle_conflicts ORDER BY seen_ms,inst,tf,open_ms LIMIT ?", limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Conflict{}
	for rows.Next() {
		var c Conflict
		var open, seen int64
		var stored, received string
		if err := rows.Scan(&c.Instrument, &c.Timeframe, &open, &stored, &received, &c.Source, &seen); err != nil {
			return nil, 0, err
		}
		if json.Unmarshal([]byte(stored), &c.Stored) != nil || json.Unmarshal([]byte(received), &c.Received) != nil {
			return nil, 0, errors.New("invalid conflict record")
		}
		c.OpenTime, c.SeenAt = time.UnixMilli(open).UTC(), time.UnixMilli(seen).UTC()
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// Series summarizes one stored candle series.
type Series struct {
	Instrument string    `json:"instrument"`
	Timeframe  string    `json:"timeframe"`
	Candles    int64     `json:"candles"`
	First      time.Time `json:"first_open_time"`
	Last       time.Time `json:"last_open_time"`
	Missing    int64     `json:"missing_slots" jsonschema:"slots between the first and last candle that are not stored"`
}

// AllSeries lists every stored series with its slot count and holes.
func (s *Store) AllSeries(ctx context.Context) ([]Series, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT inst,tf,count(*),min(open_ms),max(open_ms) FROM candles GROUP BY inst,tf ORDER BY inst,tf")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Series{}
	for rows.Next() {
		var r Series
		var first, last int64
		if err := rows.Scan(&r.Instrument, &r.Timeframe, &r.Candles, &first, &last); err != nil {
			return nil, err
		}
		if step := bars.Steps[r.Timeframe].Milliseconds(); step > 0 {
			r.Missing = (last-first)/step + 1 - r.Candles
		}
		r.First, r.Last = time.UnixMilli(first).UTC(), time.UnixMilli(last).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

// Gap is a run of missing slots between two stored candles.
type Gap struct {
	Instrument string    `json:"instrument"`
	Timeframe  string    `json:"timeframe"`
	From       time.Time `json:"first_missing_open_time"`
	To         time.Time `json:"next_stored_open_time"`
	Slots      int64     `json:"slots"`
}

// Gaps lists the holes of one series, oldest first, up to limit.
func (s *Store) Gaps(ctx context.Context, inst, frame string, limit int) ([]Gap, error) {
	if err := checkSeries(inst, frame); err != nil {
		return nil, err
	}
	step := bars.Steps[frame].Milliseconds()
	rows, err := s.db.QueryContext(ctx, `SELECT prev, open_ms FROM (
 SELECT open_ms, LAG(open_ms) OVER (ORDER BY open_ms) AS prev FROM candles WHERE inst=? AND tf=?)
 WHERE prev IS NOT NULL AND open_ms-prev>? ORDER BY open_ms LIMIT ?`, inst, frame, step, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Gap{}
	for rows.Next() {
		var prev, next int64
		if err := rows.Scan(&prev, &next); err != nil {
			return nil, err
		}
		out = append(out, Gap{Instrument: inst, Timeframe: frame, From: time.UnixMilli(prev + step).UTC(), To: time.UnixMilli(next).UTC(), Slots: (next-prev)/step - 1})
	}
	return out, rows.Err()
}

// EachCandle streams the stored candles opening in [from, to), oldest first.
func (s *Store) EachCandle(ctx context.Context, inst, frame string, from, to int64, fn func(okx.Candle) error) error {
	if err := checkSeries(inst, frame); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT open_ms,open,high,low,close,volume,quote_volume FROM candles
 WHERE inst=? AND tf=? AND open_ms>=? AND open_ms<? ORDER BY open_ms`, inst, frame, from, to)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		c := okx.Candle{Confirmed: true}
		if err := rows.Scan(&c.OpenMS, &c.Open, &c.High, &c.Low, &c.Close, &c.Volume, &c.QuoteVolume); err != nil {
			return err
		}
		if err := fn(c); err != nil {
			return err
		}
	}
	return rows.Err()
}
