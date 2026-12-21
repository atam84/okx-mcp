// Command news-collector collects public feeds separately from the MCP server.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"okx-mcp/internal/news"
	"okx-mcp/internal/news/collector"
	"os"
	"os/signal"
)

func main() {
	db := flag.String("db", "", "absolute SQLite path (default OKX_NEWS_DB or user data directory)")
	source := flag.String("source", "", "public source ID")
	list := flag.Bool("sources", false, "list approved sources")
	pages := flag.Int("pages", 1, "OKX announcement pages (1..20)")
	calendar := flag.Bool("calendar", false, "import a calendar JSON array from stdin")
	pair := flag.String("prices", "", "collect confirmed Spot minute closes with BTC-USDT")
	before := flag.Int64("before-ms", 0, "historical candle cursor, default now")
	watch := flag.Duration("watch", 0, "poll interval of at least 1m and print new events as JSON")
	count := flag.Int("count", 0, "polls, zero until interrupted")
	flag.Parse()
	if *list {
		for _, s := range collector.Sources() {
			fmt.Println(s)
		}
		return
	}
	var n int
	var err error
	if *watch != 0 {
		if *calendar || *pair != "" || *pages != 1 || *source == "" {
			flag.Usage()
			os.Exit(2)
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		enc := json.NewEncoder(os.Stdout)
		err = collector.Watch(ctx, *db, *source, nil, *watch, *count, func(events news.Results) error { return enc.Encode(events) })
		if err == nil || ctx.Err() != nil {
			return
		}
	} else if *pair != "" {
		if *source != "" || *calendar {
			flag.Usage()
			os.Exit(2)
		}
		n, err = news.SyncPrices(context.Background(), *db, *pair, *before)
	} else if *calendar {
		if *source != "" || *pages != 1 {
			flag.Usage()
			os.Exit(2)
		}
		var raw []byte
		raw, err = io.ReadAll(io.LimitReader(os.Stdin, 1<<20+1))
		if err == nil {
			n, err = collector.Calendar(context.Background(), *db, raw)
		}
	} else {
		n, err = collector.SyncPages(context.Background(), *db, *source, *pages)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%d new records\n", n)
}
