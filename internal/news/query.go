package news

import (
	"cmp"
	"context"
	"errors"
	model "github.com/atam84/okx-mcp/sdk/go/news"
	"okx-mcp/internal/dashboard"
	"slices"
	"strings"
	"time"
)

// Query filters locally stored news. Since and AsOf use availability, the local
// receipt time that keeps replays free of look-ahead. The Published bounds
// select a publication window instead.
type Query struct {
	Assets          []string `json:"assets,omitempty" jsonschema:"uppercase asset tickers, e.g. SOL"`
	Search          string   `json:"search,omitempty" jsonschema:"case-insensitive headline search"`
	Since           int64    `json:"since_ms,omitempty" jsonschema:"keep news available (locally received) at or after this UTC Unix millisecond time; not the publication time"`
	PublishedSince  int64    `json:"published_since_ms,omitempty" jsonschema:"keep news published at or after this UTC Unix millisecond time"`
	PublishedBefore int64    `json:"published_before_ms,omitempty" jsonschema:"keep news published strictly before this UTC Unix millisecond time; pass the last published_ms to page back"`
	AsOf            int64    `json:"as_of_ms,omitempty" jsonschema:"decision time in UTC Unix milliseconds, default now; hides news received later"`
	Limit           int      `json:"limit,omitempty" jsonschema:"1 to 100 events, default 20, most recently published first"`
	Upcoming        bool     `json:"upcoming,omitempty" jsonschema:"only scheduled events after as_of_ms, nearest first"`
}
type Item struct {
	Article model.Article        `json:"article"`
	Assets  []string             `json:"assets"`
	Class   model.Classification `json:"classification"`
	Reports int                  `json:"reports"`
	Origins int                  `json:"origins"`
}
type Results struct {
	AsOf      int64  `json:"as_of_ms"`
	Items     []Item `json:"items"`
	Truncated bool   `json:"truncated"`
}

func AccountAssets(a dashboard.Account) []string {
	set := map[string]bool{}
	for _, h := range a.Portfolio.Holdings {
		set[h.Asset] = true
	}
	for _, p := range a.Positions {
		asset, _, _ := strings.Cut(p.InstID, "-")
		set[asset] = true
	}
	var out []string
	for asset := range set {
		if asset != "" {
			out = append(out, asset)
		}
	}
	slices.Sort(out)
	return out
}

// newestFirst orders events so that a limit keeps the most recently published
// ones. Imports share one availability time, so it cannot order them. Calendar
// queries list the nearest scheduled event first.
func newestFirst(events []model.Event, upcoming bool) {
	slices.SortStableFunc(events, func(x, y model.Event) int {
		a, b := x.Article, y.Article
		if upcoming && a.EventMS != b.EventMS {
			return cmp.Compare(a.EventMS, b.EventMS)
		}
		if c := cmp.Compare(b.PublishedMS, a.PublishedMS); c != 0 {
			return c
		}
		return cmp.Compare(b.AvailableMS, a.AvailableMS)
	})
}

func (s *Store) QueryNews(ctx context.Context, q Query) (Results, error) {
	now := time.Now().UnixMilli()
	if q.AsOf == 0 {
		q.AsOf = now
	}
	if q.Limit == 0 {
		q.Limit = 20
	}
	if q.Limit < 1 || q.Limit > 100 || q.Since < 0 || q.AsOf > now || q.Since > q.AsOf || len(q.Search) > 200 || len(q.Assets) > 200 {
		return Results{}, errors.New("invalid query, use 1..100 results and a past time range")
	}
	if q.PublishedSince < 0 || q.PublishedBefore < 0 || q.PublishedBefore > 0 && q.PublishedSince >= q.PublishedBefore {
		return Results{}, errors.New("invalid publication window, published_since_ms must precede published_before_ms")
	}
	q.Assets = slices.Clone(q.Assets)
	for i, asset := range q.Assets {
		q.Assets[i] = strings.ToUpper(strings.TrimSpace(asset))
	}
	items, err := s.Latest(ctx, q.AsOf, 10000)
	if err != nil {
		return Results{}, err
	}
	result := Results{AsOf: q.AsOf, Items: []Item{}, Truncated: len(items) == 10000}
	match := func(asset string) bool { return slices.Contains(q.Assets, asset) }
	events := model.Group(items, q.AsOf)
	newestFirst(events, q.Upcoming)
	for _, e := range events {
		a := e.Article
		if a.AvailableMS < q.Since || a.PublishedMS < q.PublishedSince || q.PublishedBefore > 0 && a.PublishedMS >= q.PublishedBefore || q.Upcoming && a.EventMS <= q.AsOf || !strings.Contains(strings.ToLower(a.Title), strings.ToLower(q.Search)) {
			continue
		}
		assets := model.Assets(a, q.Assets...)
		if len(q.Assets) > 0 && !slices.ContainsFunc(assets, match) {
			continue
		}
		if len(result.Items) >= q.Limit {
			result.Truncated = true
			break
		}
		result.Items = append(result.Items, Item{a, assets, model.Classify(a), len(e.Reports), e.Origins})
	}
	return result, nil
}

// AssetNews returns, for each requested asset, the newest events published
// in [since, asOf] that mention it, at most perAsset each. It only reads.
func (s *Store) AssetNews(ctx context.Context, assets []string, since, asOf int64, perAsset int) (map[string][]Item, error) {
	if since < 0 || asOf <= since || perAsset < 1 || perAsset > 100 || len(assets) > 1000 {
		return nil, errors.New("invalid asset news query")
	}
	items, err := s.Latest(ctx, asOf, 10000)
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, a := range assets {
		wanted[a] = true
	}
	events := model.Group(items, asOf)
	newestFirst(events, false)
	out := map[string][]Item{}
	for _, e := range events {
		a := e.Article
		if a.PublishedMS < since || a.PublishedMS > asOf {
			continue
		}
		mentioned := model.Assets(a, assets...)
		for _, asset := range mentioned {
			if wanted[asset] && len(out[asset]) < perAsset {
				out[asset] = append(out[asset], Item{a, mentioned, model.Classify(a), len(e.Reports), e.Origins})
			}
		}
	}
	return out, nil
}
