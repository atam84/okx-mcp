// Package collector is the network boundary for public news. No user URL,
// account client, access token, redirects or plugin execution is accepted.
package collector

import (
	"context"
	"errors"
	"fmt"
	model "github.com/atam84/okx-mcp/sdk/go/news"
	"io"
	"net/http"
	"okx-mcp/internal/news"
	"slices"
	"time"
)

type feed struct {
	url    string
	decode func([]byte, int64) ([]model.Article, error)
}

var sources = map[string]feed{
	"solana": {"https://status.solana.com/history.rss", rss("solana")},
	"fed":    {"https://www.federalreserve.gov/feeds/press_all.xml", rss("fed")}, "okx": {"https://www.okx.com/api/v5/support/announcements", announcements}}

func Sources() []string {
	out := []string{}
	for id := range sources {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}
func fetch(ctx context.Context, client *http.Client, f feed) ([]model.Article, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Language", "en-US")
	req.Header.Set("User-Agent", "okx-mcp-public-news")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("news source returned HTTP %d", resp.StatusCode)
	}
	const limit = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(raw) > limit {
		return nil, errors.New("unreadable or oversized feed")
	}
	return f.decode(raw, time.Now().UnixMilli())
}
func Sync(ctx context.Context, path, id string) (int, error) {
	return SyncPages(ctx, path, id, 1)
}
func SyncPages(ctx context.Context, path, id string, pages int) (int, error) {
	if pages < 1 || pages > 20 || id != "okx" && pages != 1 {
		return 0, errors.New("expected 1 to 20 OKX pages or one RSS page")
	}
	f, ok := sources[id]
	if !ok {
		return 0, errors.New("unknown news source")
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var items []model.Article
	for page := 1; page <= pages; page++ {
		if page > 1 {
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
		request := f
		if id == "okx" {
			request.url += fmt.Sprintf("?page=%d", page)
		}
		batch, err := fetch(ctx, client, request)
		if err != nil {
			return 0, err
		}
		if len(batch) == 0 {
			break
		}
		items = append(items, batch...)
	}
	s, err := news.Open(path, true)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	// All pages become usable together, after the last response arrives.
	ready := time.Now().UnixMilli()
	for i := range items {
		items[i].AvailableMS = ready
	}
	return s.Save(ctx, items)
}
