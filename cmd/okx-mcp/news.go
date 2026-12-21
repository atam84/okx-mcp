package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"okx-mcp/internal/dashboard"
	"okx-mcp/internal/localdata"
	"okx-mcp/internal/news"
	"okx-mcp/internal/news/collector"
	"os"
	"os/signal"
	"strings"
	"time"
)

func newsDBFlag(fs *flag.FlagSet) *string {
	return fs.String("news-db", "", "absolute path to the news SQLite file (default OKX_NEWS_DB or user data directory)")
}

func runNews(args []string) error {
	action := "latest"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	switch action {
	case "impact", "backtest", "compare":
		ids := map[string]string{"impact": "news-impact-analyzer", "backtest": "news-event-backtester", "compare": "news-market-strategy"}
		return runPlugins(append([]string{"run", ids[action]}, args...))
	}
	fs := flag.NewFlagSet("news", flag.ContinueOnError)
	db := newsDBFlag(fs)
	out := fs.String("out", "", "new local HTML report path for dashboard")
	source := fs.String("source", "okx", "approved source ID for sync or alerts")
	pages := fs.Int("pages", 1, "OKX pages, 1..20")
	asset := fs.String("asset", "", "comma-separated asset tickers")
	input := fs.String("input", "", "portfolio snapshot in the dashboard account JSON format")
	pair := fs.String("pair", "", "Spot pair for prices or sync-prices")
	watch := fs.Duration("watch", time.Minute, "minimum interval 1m for alerts")
	count := fs.Int("count", 1, "poll count for alerts, 0 until interrupted")
	file := fs.String("file", "", "import-unlocks: JSON or CSV unlock calendar of one source")
	days := fs.Int("days", 30, "unlocks: days after the start, 1..180")
	var q news.Query
	fs.StringVar(&q.Search, "query", "", "case-insensitive headline search")
	fs.IntVar(&q.Limit, "limit", 20, "maximum events, 1..100")
	fs.Int64Var(&q.AsOf, "as-of-ms", 0, "decision time in UTC Unix milliseconds, default now")
	fs.Int64Var(&q.Since, "since-ms", 0, "availability start in UTC Unix milliseconds: local receipt time, not publication")
	fs.Int64Var(&q.PublishedSince, "published-since-ms", 0, "publication start in UTC Unix milliseconds, inclusive")
	fs.Int64Var(&q.PublishedBefore, "published-before-ms", 0, "publication end in UTC Unix milliseconds, exclusive; use the last published_ms to page back")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *asset != "" {
		for _, a := range strings.Split(*asset, ",") {
			q.Assets = append(q.Assets, strings.ToUpper(strings.TrimSpace(a)))
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	enc := json.NewEncoder(os.Stdout)
	sourceSet := false
	fs.Visit(func(f *flag.Flag) { sourceSet = sourceSet || f.Name == "source" })
	if (action == "import-unlocks") != (*file != "") {
		return errors.New("-file goes with news import-unlocks, which needs it")
	}
	switch action {
	case "import-unlocks":
		name := ""
		if sourceSet {
			name = *source
		}
		return importUnlocks(ctx, enc, *db, *file, name)
	case "unlocks":
		return listUnlocks(ctx, enc, *db, q.Assets, q.AsOf, *days)
	case "sources":
		return enc.Encode(collector.Sources())
	case "sync", "sync-prices":
		var n int
		var err error
		if action == "sync" {
			n, err = collector.SyncPages(ctx, *db, *source, *pages)
		} else {
			n, err = news.SyncPrices(ctx, *db, *pair, q.AsOf)
		}
		if err != nil {
			return err
		}
		return enc.Encode(map[string]int{"added": n})
	case "alerts":
		return collector.Watch(ctx, *db, *source, q.Assets, *watch, *count, func(r news.Results) error { return enc.Encode(r) })
	case "portfolio":
		var a dashboard.Account
		if err := localdata.Read(*input, &a); err != nil {
			return err
		}
		q.Assets = news.AccountAssets(a)
		if len(q.Assets) == 0 {
			return errors.New("no portfolio assets")
		}
	case "calendar":
		q.Upcoming = true
	case "search":
		if q.Search == "" {
			return errors.New("search requires -query")
		}
	case "prices", "latest", "history", "dashboard":
	default:
		return errors.New("unknown news action, see help news")
	}
	s, err := news.Open(*db, false)
	if err != nil {
		return err
	}
	defer s.Close()
	if action == "prices" {
		if q.AsOf == 0 {
			q.AsOf = time.Now().UnixMilli()
		}
		points, err := s.Prices(ctx, *pair, q.Since, q.AsOf)
		if err != nil {
			return err
		}
		return enc.Encode(points)
	}
	result, err := s.QueryNews(ctx, q)
	if err != nil {
		return err
	}
	if action == "dashboard" {
		return news.WriteReport(*out, result)
	}
	return enc.Encode(result)
}

// importUnlocks reads one source's calendar. The first import upgrades the
// news database to schema 3.
func importUnlocks(ctx context.Context, enc *json.Encoder, db, path, source string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	parsed, err := news.ParseUnlocks(f, source)
	if err != nil {
		return err
	}
	s, err := news.Open(db, true)
	if err != nil {
		return err
	}
	defer s.Close()
	r, err := s.ImportUnlocks(ctx, parsed, time.Now())
	if err != nil {
		return err
	}
	return enc.Encode(r)
}

func listUnlocks(ctx context.Context, enc *json.Encoder, db string, assets []string, asOfMS int64, days int) error {
	if days < 1 || days > 180 {
		return errors.New("-days must be 1 to 180")
	}
	at := time.Now().UTC()
	if asOfMS > 0 {
		at = time.UnixMilli(asOfMS).UTC()
	}
	s, err := news.Open(db, false)
	if err != nil {
		return err
	}
	defer s.Close()
	cal, err := s.Unlocks(ctx, assets, at.AddDate(0, 0, -1), at.AddDate(0, 0, days))
	if err != nil {
		return err
	}
	return enc.Encode(cal)
}
