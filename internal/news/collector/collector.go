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

var sources = map[string]feed{}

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
	f, ok := sources[id]
	if !ok {
		return 0, errors.New("unknown news source")
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	items, err := fetch(ctx, client, f)
	if err != nil {
		return 0, err
	}
	s, err := news.Open(path, true)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	return s.Save(ctx, items)
}
