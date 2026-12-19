package mcpserver

import (
	"cmp"
	"context"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type moversInput struct {
	MinVolume string `json:"min_volume_24h_usdt,omitempty" jsonschema:"inclusive 24h quote volume threshold, default 0 USDT"`
	Limit     *int   `json:"limit,omitempty" jsonschema:"number of instruments per side from 1 to 50, default 10"`
}
type SpotMover struct {
	Instrument string    `json:"instrument"`
	At         time.Time `json:"observed_at"`
	Open       string    `json:"open_24h"`
	Last       string    `json:"last"`
	Volume     string    `json:"volume_24h_usdt"`
	Change     string    `json:"change_pct"`
}
type SpotMovers struct {
	GeneratedAt time.Time      `json:"generated_at"`
	MinVolume   string         `json:"min_volume_24h_usdt"`
	Limit       int            `json:"limit"`
	Gainers     []SpotMover    `json:"gainers"`
	Losers      []SpotMover    `json:"losers"`
	Unchanged   int            `json:"unchanged"`
	Eligible    int            `json:"eligible" jsonschema:"all usable instruments above or at the volume threshold, including flat prices"`
	Excluded    map[string]int `json:"excluded" jsonschema:"excluded counts by reason before ranking"`
}

func (s *service) getSpotMovers(ctx context.Context, _ *mcp.CallToolRequest, in moversInput) (*mcp.CallToolResult, SpotMovers, error) {
	out := SpotMovers{Limit: 10, MinVolume: cmp.Or(strings.TrimSpace(in.MinVolume), "0"), Gainers: []SpotMover{}, Losers: []SpotMover{}, Excluded: map[string]int{}}
	if in.Limit != nil {
		out.Limit = *in.Limit
	}
	minVolume := marketDecimal(out.MinVolume)
	if minVolume == nil || out.Limit < 1 || out.Limit > 50 {
		return nil, out, fmt.Errorf("expected non-negative min_volume_24h_usdt and limit from 1 to 50")
	}
	rows := map[string]*spotObservation{}
	if err := s.loadSpotRows(ctx, rows); err != nil {
		return nil, out, err
	}
	out.GeneratedAt = s.opts.Now().UTC()
	type candidate struct {
		mover  SpotMover
		change *big.Rat
	}
	var up, down []candidate
	for id, row := range rows {
		var info LiquidityResult
		if reason := row.validate(&info, out.GeneratedAt); reason != "" {
			out.Excluded[reason]++
			continue
		}
		if row.instrument.ListTime != "" {
			listed, err := exchangeTime(row.instrument.ListTime)
			if err != nil || info.ObservedAt.Sub(listed) < 24*time.Hour {
				out.Excluded["missing_24h_history"]++
				continue
			}
		}
		if marketDecimal(info.Volume24hUSDT).Cmp(minVolume) < 0 {
			out.Excluded["low_volume"]++
			continue
		}
		t := row.ticker
		last, open := marketDecimal(string(t.Last)), marketDecimal(string(t.Open24h))
		if last == nil || last.Sign() == 0 || open == nil || open.Sign() == 0 {
			out.Excluded["invalid_price"]++
			continue
		}
		out.Eligible++
		change := pctChangeRat(last, open)
		c := candidate{SpotMover{Instrument: id, At: *info.ObservedAt, Open: string(t.Open24h), Last: string(t.Last), Volume: info.Volume24hUSDT, Change: preciseDecimal(change)}, change}
		switch change.Sign() {
		case 1:
			up = append(up, c)
		case -1:
			down = append(down, c)
		default:
			out.Unchanged++
		}
	}
	// Never rank on rounded display values. Resolve exact ties by instrument ID.
	rank := func(items []candidate, dir int) []SpotMover {
		slices.SortFunc(items, func(a, b candidate) int {
			return cmp.Or(dir*a.change.Cmp(b.change), strings.Compare(a.mover.Instrument, b.mover.Instrument))
		})
		winners := make([]SpotMover, min(out.Limit, len(items)))
		for i := range winners {
			winners[i] = items[i].mover
		}
		return winners
	}
	out.Gainers, out.Losers = rank(up, -1), rank(down, 1)
	return nil, out, nil
}
