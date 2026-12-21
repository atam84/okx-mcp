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

type Query struct {
	Assets   []string `json:"assets,omitempty"`
	Search   string   `json:"search,omitempty"`
	Since    int64    `json:"since_ms,omitempty"`
	AsOf     int64    `json:"as_of_ms,omitempty"`
	Limit    int      `json:"limit,omitempty"`
	Upcoming bool     `json:"upcoming,omitempty"`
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
		if a.AvailableMS < q.Since || q.Upcoming && a.EventMS <= q.AsOf || !strings.Contains(strings.ToLower(a.Title), strings.ToLower(q.Search)) {
			continue
		}
		assets := model.Assets(a)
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
