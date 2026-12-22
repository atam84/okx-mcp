package datastore

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/okx"
)

// PutTickers keeps snapshots of the given Spot tickers, once per instrument
// and OKX timestamp.
func (s *Store) PutTickers(ctx context.Context, list []okx.Ticker) (int, error) {
	if len(list) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	insert, err := tx.PrepareContext(ctx, `INSERT INTO tickers(inst,ts_ms,last,bid,bid_size,ask,ask_size,open24h,high24h,low24h,volume24h,quote_volume24h)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(inst,ts_ms) DO NOTHING`)
	if err != nil {
		return 0, err
	}
	defer insert.Close()
	added := 0
	for _, t := range list {
		ts, err := strconv.ParseInt(string(t.Ts), 10, 64)
		if err != nil || ts <= 0 || checkSeries(t.InstID, "1m") != nil {
			return 0, fmt.Errorf("invalid ticker for %q", t.InstID)
		}
		res, err := insert.ExecContext(ctx, t.InstID, ts, string(t.Last), string(t.BidPx), string(t.BidSz), string(t.AskPx), string(t.AskSz),
			string(t.Open24h), string(t.High24h), string(t.Low24h), string(t.Vol24h), string(t.VolCcy24h))
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			added++
		}
	}
	return added, tx.Commit()
}

// Tickers returns the snapshots of one instrument taken in [from, to), oldest first.
func (s *Store) Tickers(ctx context.Context, inst string, from, to time.Time) ([]okx.Ticker, error) {
	if err := checkSeries(inst, "1m"); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT ts_ms,last,bid,bid_size,ask,ask_size,open24h,high24h,low24h,volume24h,quote_volume24h
 FROM tickers WHERE inst=? AND ts_ms>=? AND ts_ms<? ORDER BY ts_ms`, inst, from.UnixMilli(), to.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []okx.Ticker{}
	for rows.Next() {
		t := okx.Ticker{InstType: "SPOT", InstID: inst}
		var ts int64
		if err := rows.Scan(&ts, &t.Last, &t.BidPx, &t.BidSz, &t.AskPx, &t.AskSz, &t.Open24h, &t.High24h, &t.Low24h, &t.Vol24h, &t.VolCcy24h); err != nil {
			return nil, err
		}
		t.Ts = okx.Text(strconv.FormatInt(ts, 10))
		out = append(out, t)
	}
	return out, rows.Err()
}

// TickerStats counts the snapshots and their time span.
type TickerStats struct {
	Instruments int        `json:"instruments"`
	Snapshots   int64      `json:"snapshots"`
	First       *time.Time `json:"first,omitempty"`
	Last        *time.Time `json:"last,omitempty"`
}

func (s *Store) TickerStats(ctx context.Context) (TickerStats, error) {
	var r TickerStats
	var first, last *int64
	err := s.db.QueryRowContext(ctx, "SELECT count(DISTINCT inst), count(*), min(ts_ms), max(ts_ms) FROM tickers").Scan(&r.Instruments, &r.Snapshots, &first, &last)
	if first != nil && last != nil {
		f, l := time.UnixMilli(*first).UTC(), time.UnixMilli(*last).UTC()
		r.First, r.Last = &f, &l
	}
	return r, err
}

// Retention keeps candles of a timeframe, or ticker snapshots under the key
// "tickers", for a duration. Absent keys and zero durations keep everything.
type Retention map[string]time.Duration

// DefaultRetention follows the data store proposal: 1m 30 days, 5m 180 days,
// 1h two years, 4h and daily candles forever, tickers 7 days.
var DefaultRetention = Retention{"1m": 30 * 24 * time.Hour, "5m": 180 * 24 * time.Hour, "1h": 730 * 24 * time.Hour, "tickers": 7 * 24 * time.Hour}

// Prune deletes what is older than the retention and returns the counts.
func (s *Store) Prune(ctx context.Context, keep Retention, now time.Time) (map[string]int64, error) {
	out := map[string]int64{}
	for key, d := range keep {
		if d <= 0 {
			continue
		}
		cut := now.Add(-d).UnixMilli()
		var query string
		var args []any
		if key == "tickers" {
			query, args = "DELETE FROM tickers WHERE ts_ms<?", []any{cut}
		} else {
			if err := checkSeries("BTC-USDT", key); err != nil {
				return nil, err
			}
			query, args = "DELETE FROM candles WHERE tf=? AND open_ms<?", []any{key, cut}
		}
		res, err := s.db.ExecContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		if out[key], err = res.RowsAffected(); err != nil {
			return nil, err
		}
		if key == "tickers" {
			continue
		}
		// Indicators leave with their candles.
		if res, err = s.db.ExecContext(ctx, "DELETE FROM indicators WHERE tf=? AND open_ms<?", key, cut); err != nil {
			return nil, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n > 0 {
			out["indicators"] += n
		}
	}
	return out, nil
}

// ParseRetention reads "1m=30d,5m=180d,tickers=7d". Durations accept a day
// suffix (d) or Go units; 0 keeps everything. Keys are timeframes or tickers.
func ParseRetention(spec string) (Retention, error) {
	out := Retention{}
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, value, ok := strings.Cut(part, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if _, frame := bars.Steps[key]; !ok || (!frame && key != "tickers") {
			return nil, fmt.Errorf("invalid retention %q: use TIMEFRAME=DAYSd or tickers=DAYSd", part)
		}
		var d time.Duration
		if days, found := strings.CutSuffix(value, "d"); found {
			n, err := strconv.Atoi(days)
			if err != nil || n < 0 || n > 36500 {
				return nil, fmt.Errorf("invalid retention %q", part)
			}
			d = time.Duration(n) * 24 * time.Hour
		} else if value != "0" {
			var err error
			if d, err = time.ParseDuration(value); err != nil || d < time.Hour {
				return nil, fmt.Errorf("invalid retention %q: at least 1h", part)
			}
		}
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf("retention for %s given twice", key)
		}
		out[key] = d
	}
	return out, nil
}

// String formats the retention in the form ParseRetention reads.
func (r Retention) String() string {
	keys := append(append([]string{}, bars.Order...), "tickers")
	var parts []string
	for _, k := range keys {
		if d, ok := r[k]; ok {
			if d%(24*time.Hour) == 0 {
				parts = append(parts, fmt.Sprintf("%s=%dd", k, d/(24*time.Hour)))
			} else {
				parts = append(parts, k+"="+d.String())
			}
		}
	}
	return strings.Join(parts, ",")
}
