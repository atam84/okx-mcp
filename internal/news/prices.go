package news

import (
	"context"
	"errors"
	model "github.com/atam84/okx-mcp/sdk/go/news"
	"math"
	"okx-mcp/internal/okx"
	"regexp"
	"strconv"
	"time"
)

var spotPair = regexp.MustCompile("^[A-Z0-9]{2,16}-USDT$")

type market interface {
	HistoryCandles(context.Context, string, string, int64, int) ([]okx.Candle, error)
}

func SyncPrices(ctx context.Context, path, pair string, before int64) (int, error) {
	client, err := okx.NewProductionClient(okx.Options{})
	if err != nil {
		return 0, err
	}
	s, err := Open(path, true)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	return s.savePrices(ctx, client, pair, before)
}
func (s *Store) savePrices(ctx context.Context, c market, pair string, before int64) (int, error) {
	if !spotPair.MatchString(pair) || before < 0 {
		return 0, errors.New("expected SPOT-USDT pair and nonnegative cursor")
	}
	if before == 0 {
		before = time.Now().UnixMilli()
	}
	pairs := []string{pair}
	if pair != "BTC-USDT" {
		pairs = append(pairs, "BTC-USDT")
	}
	rows := map[string][]okx.Candle{}
	for _, p := range pairs {
		quotes, err := c.HistoryCandles(ctx, p, "1m", before, 100)
		if err != nil {
			return 0, err
		}
		rows[p] = quotes
	}
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	added := 0
	for p, quotes := range rows {
		for _, q := range quotes {
			if !q.Confirmed || q.OpenMS > before-60000 {
				continue
			}
			price, e := strconv.ParseFloat(q.Close, 64)
			volume, v := strconv.ParseFloat(q.Volume, 64)
			if e != nil || v != nil || price <= 0 || volume < 0 || math.IsNaN(price+volume) || math.IsInf(price+volume, 0) || q.OpenMS <= 0 {
				return 0, errors.New("invalid candle")
			}
			r, err := tx.ExecContext(ctx, "INSERT INTO prices VALUES(?,?,?,?) ON CONFLICT DO NOTHING", p, q.OpenMS+60000, price, volume)
			if err != nil {
				return 0, err
			}
			n, err := r.RowsAffected()
			if err != nil {
				return 0, err
			}
			added += int(n)
		}
	}
	return added, tx.Commit()
}
func (s *Store) Prices(ctx context.Context, pair string, start, end int64) ([]model.Point, error) {
	if !spotPair.MatchString(pair) || start < 0 || end < start {
		return nil, errors.New("invalid interval or pair")
	}
	rows, err := s.QueryContext(ctx, `SELECT p.close_ms,p.price,p.volume,b.price FROM prices p JOIN prices b ON p.close_ms=b.close_ms AND b.pair='BTC-USDT' WHERE p.pair=? AND p.close_ms BETWEEN ? AND ? ORDER BY p.close_ms LIMIT 2001`, pair, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Point{}
	for rows.Next() {
		var p model.Point
		if err = rows.Scan(&p.MS, &p.Price, &p.Volume, &p.Benchmark); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if len(out) > 2000 {
		return nil, errors.New("narrow the range to 2000 observations")
	}
	return out, rows.Err()
}
