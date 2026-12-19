// Package history keeps account data locally across read-only synchronizations.
package history

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"okx-mcp/internal/localdata"
	"okx-mcp/internal/okx"
)

type Source interface {
	AccountConfig(context.Context) (okx.AccountConfig, error)
	Demo() bool
}

func Account(ctx context.Context, c Source) (string, error) {
	cfg, err := c.AccountConfig(ctx)
	if err != nil {
		return "", err
	}
	if cfg.UID == "" || !okx.EvaluatePermissions(cfg, false, c.Demo()).Accepted {
		return "", fmt.Errorf("a verified read-only account is required")
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%t/%s", c.Demo(), cfg.UID)))), nil
}

type FillSource interface {
	Source
	Fills(context.Context, okx.FillQuery) ([]okx.Fill, error)
}

type Period struct {
	Start int64 `json:"start_ms"`
	End   int64 `json:"end_ms"`
}
type Coverage struct {
	Version int      `json:"archive_version"`
	Account string   `json:"account_hash"`
	Market  string   `json:"market"`
	Since   int64    `json:"since_ms"`
	Through int64    `json:"through_ms"`
	Gaps    []Period `json:"gaps"`
	Count   int      `json:"count"`
}
type Archive struct {
	Coverage
	Fills []okx.Fill `json:"fills"`
}

func validMarket(m string) bool {
	switch m {
	case okx.InstSpot, okx.InstMargin, okx.InstSwap, okx.InstFutures, okx.InstOption:
		return true
	}
	return false
}
func fillTime(f okx.Fill) int64 {
	raw := f.FillTime
	if raw == "" {
		raw = f.Ts
	}
	ms, _ := strconv.ParseInt(string(raw), 10, 64)
	return ms
}
func addFill(f okx.Fill, market string, start, end int64, byID map[string]okx.Fill) error {
	ts, err := strconv.ParseInt(string(f.Ts), 10, 64)
	if err != nil || ts < start || ts > end || fillTime(f) <= 0 || f.InstID == "" || f.InstType != market || strings.TrimSpace(f.BillID) == "" {
		return fmt.Errorf("invalid fill identity, market or timestamp")
	}
	if old, ok := byID[f.BillID]; ok && old != f {
		return fmt.Errorf("conflicting records for a bill ID")
	}
	byID[f.BillID] = f
	return nil
}
func (a Archive) index() (map[string]okx.Fill, error) {
	if a.Version != 1 || len(a.Account) != 64 || !validMarket(a.Market) || a.Since <= 0 || a.Through < a.Since || a.Count != len(a.Fills) {
		return nil, fmt.Errorf("invalid archive")
	}
	prev := a.Since - 1
	for _, g := range a.Gaps {
		if g.Start <= prev || g.Start > g.End || g.End >= a.Through {
			return nil, fmt.Errorf("invalid gap")
		}
		prev = g.End
	}
	rows := map[string]okx.Fill{}
	for _, f := range a.Fills {
		if err := addFill(f, a.Market, a.Since, a.Through, rows); err != nil {
			return nil, err
		}
	}
	if len(rows) != a.Count {
		return nil, fmt.Errorf("duplicate stored bill ID")
	}
	return rows, nil
}
func LoadArchive(path string) (Archive, error) {
	var a Archive
	if err := localdata.Read(path, &a); err != nil {
		return Archive{}, err
	}
	_, err := a.index()
	return a, err
}

func Sync(ctx context.Context, c FillSource, path, market string, since, now time.Time) (Coverage, error) {
	if !validMarket(market) {
		return Coverage{}, fmt.Errorf("invalid archive market")
	}
	account, err := Account(ctx, c)
	if err != nil {
		return Coverage{}, err
	}
	// Keep clear of the three-calendar-month boundary and overlap the last
	// day to pick up records delivered late. Bounds on ts are inclusive.
	earliest := now.Add(-88 * 24 * time.Hour).UnixMilli()
	end := now.Add(-time.Minute).UnixMilli()
	a, err := localdata.Update(path, func(a *Archive, fresh bool) error {
		rows := map[string]okx.Fill{}
		if fresh {
			start := earliest
			if !since.IsZero() {
				start = since.UnixMilli()
			}
			if start < 1 || start >= end {
				return fmt.Errorf("invalid archive start")
			}
			a.Coverage = Coverage{Version: 1, Account: account, Market: market, Since: start, Through: start - 1, Gaps: []Period{}}
		} else {
			if a.Account != account || a.Market != market || !since.IsZero() && since.UnixMilli() != a.Since {
				return fmt.Errorf("archive account, market or start mismatch")
			}
			var err error
			rows, err = a.index()
			if err != nil {
				return err
			}
			if end <= a.Through {
				return fmt.Errorf("archive already current or clock moved backwards")
			}
		}
		start := max(a.Since, a.Through-86400000+1, earliest)
		if start > a.Through+1 {
			a.Gaps = append(a.Gaps, Period{a.Through + 1, start - 1})
		}
		q := okx.FillQuery{InstType: market, Begin: time.UnixMilli(start), End: time.UnixMilli(end)}
		seen := map[string]bool{}
		for page := 0; ; page++ {
			if page >= 1000 {
				return fmt.Errorf("pagination limit reached, archive unchanged")
			}
			if page > 0 {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(220 * time.Millisecond):
				}
			}
			batch, err := c.Fills(ctx, q)
			if err != nil {
				return err
			}
			if len(batch) > okx.PageSize {
				return fmt.Errorf("oversized page")
			}
			for _, f := range batch {
				if err := addFill(f, market, start, end, rows); err != nil {
					return err
				}
			}
			if len(batch) < okx.PageSize {
				break
			}
			q.After = batch[len(batch)-1].BillID
			if seen[q.After] {
				return fmt.Errorf("repeated pagination cursor")
			}
			seen[q.After] = true
		}
		a.Through = end
		a.Fills = make([]okx.Fill, 0, len(rows))
		for _, f := range rows {
			a.Fills = append(a.Fills, f)
		}
		slices.SortFunc(a.Fills, func(x, y okx.Fill) int {
			if fillTime(x) < fillTime(y) {
				return -1
			}
			if fillTime(x) > fillTime(y) {
				return 1
			}
			return strings.Compare(x.BillID, y.BillID)
		})
		a.Count = len(rows)
		return ctx.Err()
	})
	return a.Coverage, err
}
