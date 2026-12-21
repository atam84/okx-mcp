package collector

import (
	"context"
	"errors"
	"time"

	"okx-mcp/internal/news"
)

// Watch emits new observations to the local caller. It never dispatches trades.
func Watch(ctx context.Context, path, id string, assets []string, interval time.Duration, count int, emit func(news.Results) error) error {
	if interval < time.Minute || count < 0 {
		return errors.New("watch requires at least 1m and a nonnegative count")
	}
	since := time.Now().UnixMilli()
	for i := 0; count == 0 || i < count; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(interval):
			}
		}
		if _, err := Sync(ctx, path, id); err != nil {
			return err
		}
		s, err := news.Open(path, false)
		if err != nil {
			return err
		}
		out, err := s.QueryNews(ctx, news.Query{Assets: assets, Since: since, Limit: 100})
		s.Close()
		if err != nil {
			return err
		}
		since = out.AsOf + 1
		if len(out.Items) > 0 || out.Truncated {
			if err = emit(out); err != nil {
				return err
			}
		}
	}
	return nil
}
