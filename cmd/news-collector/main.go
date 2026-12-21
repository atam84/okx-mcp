// Command news-collector collects public feeds separately from the MCP server.
package main

import (
	"context"
	"flag"
	"fmt"
	"okx-mcp/internal/news/collector"
	"os"
)

func main() {
	db := flag.String("db", "", "absolute SQLite path (default OKX_NEWS_DB or user data directory)")
	source := flag.String("source", "", "public source ID")
	list := flag.Bool("sources", false, "list approved sources")
	pages := flag.Int("pages", 1, "OKX announcement pages (1..20)")
	flag.Parse()
	if *list {
		for _, s := range collector.Sources() {
			fmt.Println(s)
		}
		return
	}
	n, err := collector.SyncPages(context.Background(), *db, *source, *pages)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%d new revisions\n", n)
}
